package settings_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/settings/settingstest"
)

// stubParser reads a document as lines. A line "bad" is a problem on that line, a line "secret NAME VALUE" is a secret
// field holding the value of NAME/value and "secretkey KEY VALUE" one holding KEY's, "app NAME" is a GitHub App
// credential, and "rule NAME HOST CRED" a rule that adds CRED and allows any request to HOST, with - for no credential.
// Parse refuses a secret field, and Read lifts it out of the text.
type stubParser struct{}

func (stubParser) Parse(text string) (settings.Parsed, error) { return stubParse(text, false) }

func (stubParser) Read(text string) (settings.Parsed, error) { return stubParse(text, true) }

func stubParse(text string, read bool) (settings.Parsed, error) {
	var p settings.Parsed
	var bad []domain.SettingsProblem
	var kept []string
	for i, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		f := strings.Fields(line)
		sec, isSecret := stubSecret(f)
		switch {
		case line == "bad":
			bad = append(bad, domain.SettingsProblem{Line: i + 1, Message: "this line is bad"})
		case isSecret && !read:
			bad = append(bad, domain.SettingsProblem{Line: i + 1, Message: "a secret field"})
		case isSecret:
			p.Secrets = append(p.Secrets, sec)
		case len(f) == 2 && f[0] == "repo":
			if _, err := domain.ParseRepo(f[1]); err != nil {
				return settings.Parsed{}, fmt.Errorf("stub repo %q: %w", f[1], err)
			}
			kept = append(kept, line)
		default:
			stubAccess(&p, f)
			kept = append(kept, line)
		}
	}
	if len(bad) > 0 {
		return settings.Parsed{}, &domain.InvalidSettingsError{Problems: bad}
	}
	p.Text = strings.Join(kept, "\n") + "\n"
	return p, nil
}

// stubSecret is the secret of a "secret" or "secretkey" line.
func stubSecret(f []string) (domain.NewSecret, bool) {
	switch {
	case len(f) == 3 && f[0] == "secretkey":
		return domain.NewSecret{Key: f[1], Value: f[2]}, true
	case len(f) == 3 && f[0] == "secret":
		return domain.NewSecret{Key: domain.SecretKey(f[1], domain.FieldValue), Value: f[2]}, true
	}
	return domain.NewSecret{}, false
}

func stubAccess(p *settings.Parsed, f []string) {
	switch {
	case len(f) == 2 && f[0] == "app":
		p.Settings.Credentials = append(p.Settings.Credentials, domain.Credential{Name: f[1], App: &domain.GitHubApp{AppID: 7}})
	case len(f) == 4 && f[0] == "gitrule":
		git := domain.Access{Entries: []domain.Entry{{Methods: []domain.Method{"GET", "POST"}, Path: "/{repo}.git/**"}}}
		p.Settings.Rules = append(p.Settings.Rules, domain.Rule{Name: f[1], Hosts: []domain.HostPort{{Host: domain.HostPattern(f[2]), Port: 443}}, Credential: f[3], Allow: git})
	case len(f) == 4 && f[0] == "rule":
		r := domain.Rule{Name: f[1], Hosts: []domain.HostPort{{Host: domain.HostPattern(f[2]), Port: 443}}, Allow: domain.Access{Any: true}}
		if f[3] != "-" {
			r.Credential, r.Inject = f[3], domain.HeaderInject{Name: "X-Key", Form: domain.SecretMark}
		}
		p.Settings.Rules = append(p.Settings.Rules, r)
	}
}

// AllowEntry adds an "entry RULE-OR-HOST ENTRY" line at the end, or answers the line that already says it.
func (stubParser) AllowEntry(text, rule, entry string, host domain.HostPort) (string, int, error) {
	where := rule
	if where == "" {
		where = host.String()
	}
	want := "entry " + where + " " + entry
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, l := range lines {
		if l == want {
			return text, i + 1, nil
		}
	}
	lines = append(lines, want)
	return strings.Join(lines, "\n") + "\n", len(lines), nil
}

// minter mints a token named after the repository, and keeps what it was asked.
type minter struct{ asked []string }

func (m *minter) Mint(_ context.Context, app domain.AppKeys, repo domain.Repo, scope domain.ForgeScope) (domain.CredentialValue, error) {
	m.asked = append(m.asked, fmt.Sprintf("app %d key %s for %s asking %s", app.AppID, app.PrivateKey, repo.Path, scope))
	return domain.CredentialValue{Value: "minted-" + string(repo.Path), Expires: time.Unix(1_700_003_600, 0)}, nil
}

func (m *minter) MintRead(_ context.Context, _ domain.AppKeys, repo domain.Repo) (domain.CredentialValue, error) {
	m.asked = append(m.asked, "read "+string(repo.Path))
	return domain.CredentialValue{Value: "read-" + string(repo.Path)}, nil
}

type reversingSealer struct{ fail bool }

func (reversingSealer) Open(sealed []byte, keyID string) ([]byte, error) {
	if keyID != "k1" {
		return nil, errors.New("another key")
	}
	return []byte(strings.ToLower(string(sealed))), nil
}

func (s reversingSealer) Seal(plain []byte) ([]byte, string, error) {
	if s.fail {
		return nil, "", errors.New("no key")
	}
	out := []byte(strings.ToUpper(string(plain)))
	return out, "k1", nil
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

type fixture struct {
	svc    *settings.Service
	store  *settingstest.Memory
	clock  *clock
	minter *minter
}

func newFixture(sealer reversingSealer) fixture {
	store := settingstest.NewMemory()
	c := &clock{now: time.Unix(1_700_000_000, 0).UTC()}
	m := &minter{}
	return fixture{svc: settings.New(store, stubParser{}, sealer, c, m), store: store, clock: c, minter: m}
}

// setSecret stores the value of key as Mia's, as the Secrets list does.
func (f fixture) setSecret(t *testing.T, key, value string) {
	t.Helper()
	if err := f.svc.SetSecret(context.Background(), domain.OrgSecretSet{Name: key, Value: value, By: "Mia"}); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

func (f fixture) save(t *testing.T, base int, text string) domain.SettingsSaved {
	t.Helper()
	got, err := f.svc.Save(context.Background(), domain.SettingsSave{Base: base, Text: text, By: "Mia"})
	if err != nil {
		t.Fatalf("save %q on v%d: %v", text, base, err)
	}
	return got
}

func TestBeforeTheFirstSaveTheDocumentIsTheInitialText(t *testing.T) {
	cur, err := newFixture(reversingSealer{}).svc.Current(context.Background())
	if err != nil || cur.N != 0 || cur.Text != settings.InitialText {
		t.Fatalf("current = %+v, %v", cur, err)
	}
}

func TestASaveMakesTheNextVersionFromTheParsedText(t *testing.T) {
	f := newFixture(reversingSealer{})
	got := f.save(t, 0, "a\n")
	want := domain.SettingsVersion{N: 1, Text: "a\n", SavedBy: "Mia", SavedAt: f.clock.now}
	if got.Unchanged || !reflect.DeepEqual(got.Version, want) {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	f.clock.now = f.clock.now.Add(time.Hour)
	if v2 := f.save(t, 1, "a\nb\n").Version; v2.N != 2 || !v2.SavedAt.Equal(f.clock.now) {
		t.Errorf("second save = %+v", v2)
	}
}

func TestASaveFromAnOldVersionIsRefusedAndNamesTheNewest(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "a\n")
	f.save(t, 1, "b\n")
	_, err := f.svc.Save(context.Background(), domain.SettingsSave{Base: 1, Text: "c\n", By: "Ken"})
	var stale *domain.StaleSettingsError
	if !errors.As(err, &stale) || stale.Newest != 2 || !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("error %v, want a StaleSettingsError naming v2", err)
	}
	if cur, _ := f.svc.Current(context.Background()); cur.N != 2 || cur.Text != "b\n" {
		t.Errorf("a refused save changed the document: %+v", cur)
	}
}

func TestAnInvalidDocumentIsRefusedWithItsLinesAndStoresNothing(t *testing.T) {
	f := newFixture(reversingSealer{})
	_, err := f.svc.Save(context.Background(), domain.SettingsSave{Base: 0, Text: "a\nbad\nsecret api hunter2\nbad\n"})
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 3 || invalid.Problems[0].Line != 2 || invalid.Problems[1].Line != 3 || invalid.Problems[2].Line != 4 {
		t.Fatalf("error %v, want problems on lines 2, 3 and 4", err)
	}
	if _, err := f.store.LatestSettings(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a refused document made a version: %v", err)
	}
	if _, err := f.store.Secret(context.Background(), "api/value"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a refused document stored a secret: %v", err)
	}
	if got := f.svc.Check("bad\n"); len(got) != 1 || got[0].Line != 1 {
		t.Errorf("check = %+v", got)
	}
	if got := f.svc.Check("fine\n"); len(got) != 0 {
		t.Errorf("check of a good document = %+v", got)
	}
}

func TestASeedIsSavedWithItsSecretsSealedApartAndNoneInTheVersion(t *testing.T) {
	f := newFixture(reversingSealer{})
	got, err := f.svc.Seed(context.Background(), "a\nsecret api hunter2\nsecret docs s3cret\n", "seed")
	if err != nil || got.N != 1 || got.Text != "a\n" || got.SavedBy != "seed" {
		t.Fatalf("seeded %+v, %v", got, err)
	}
	if strings.Contains(strings.ToLower(got.Text+got.Note), "hunter2") {
		t.Errorf("a value leaked into %+v", got)
	}
	sec, err := f.store.Secret(context.Background(), "api/value")
	if err != nil || string(sec.Ciphertext) != "HUNTER2" || sec.KeyID != "k1" || !sec.UpdatedAt.Equal(f.clock.now) {
		t.Errorf("stored secret = %+v, %v", sec, err)
	}
}

func TestAFailedSealStoresNoSeedVersion(t *testing.T) {
	f := newFixture(reversingSealer{fail: true})
	if _, err := f.svc.Seed(context.Background(), "secret api x\n", "seed"); err == nil {
		t.Fatal("seeded without a key")
	}
	if _, err := f.store.LatestSettings(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a failed seal made a version: %v", err)
	}
	if err := f.svc.SetSecret(context.Background(), domain.OrgSecretSet{Name: "api/value", Value: "x"}); err == nil {
		t.Error("set a secret without a key")
	}
}

func TestASaveThatChangesNothingMakesNoVersion(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "a\n")
	if same := f.save(t, 1, "a\n"); !same.Unchanged || same.Version.N != 1 {
		t.Errorf("same document: %+v", same)
	}
}

func TestASaveNeverDropsAStoredSecretAndASecretWriteSavesNoVersion(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "rule api api.example.com api\n")
	f.setSecret(t, "api/value", "x")
	f.save(t, 1, "plain\n")
	if _, err := f.store.Secret(context.Background(), "api/value"); err != nil {
		t.Errorf("a save dropped a stored secret: %v", err)
	}
	if err := f.svc.RemoveSecret(context.Background(), domain.OrgSecretSet{Name: "api/value"}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveSecret(context.Background(), domain.OrgSecretSet{Name: "api/value"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleting a secret with no value: %v", err)
	}
	if cur, _ := f.svc.Current(context.Background()); cur.N != 2 {
		t.Errorf("secret writes saved v%d", cur.N)
	}
}

func TestOnlyASecretKeyOfACredentialNameAndASecretFieldTakesAValue(t *testing.T) {
	f := newFixture(reversingSealer{})
	for _, key := range []string{"api", "api/token", "API/value", "/value", "a/b/value"} {
		if err := f.svc.SetSecret(context.Background(), domain.OrgSecretSet{Name: key, Value: "x"}); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%q: %v", key, err)
		}
	}
}

func TestTheSecretsListTheNamedOnesThenTheOtherStoredOnes(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "app github\nrule gh api.github.com github\nrule model api.anthropic.com anthropic\n")
	f.setSecret(t, "old/value", "x")
	f.setSecret(t, "anthropic/value", "y")
	got, err := f.svc.Secrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	type chip struct {
		name        string
		set, needed bool
	}
	var have []chip
	for _, c := range got {
		have = append(have, chip{c.Name, c.Set(), c.Needed})
	}
	want := []chip{{"github/private_key", false, true}, {"github/webhook_secret", false, false}, {"anthropic/value", true, true}, {"old/value", true, false}}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("secrets %+v, want %+v", have, want)
	}
}

func TestHistoryListsNewestFirstEachDiffedAgainstTheOneBefore(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "a\nb\n")
	f.save(t, 1, "a\nc\n")
	f.save(t, 2, "a\nc\nd\n")
	got, err := f.svc.History(context.Background())
	if err != nil || len(got) != 3 {
		t.Fatalf("history = %v, %v", got, err)
	}
	type line = domain.DiffLine
	for i, want := range [][]line{
		{{Kind: domain.DiffSame, Text: "a"}, {Kind: domain.DiffSame, Text: "c"}, {Kind: domain.DiffAdded, Text: "d"}},
		{{Kind: domain.DiffSame, Text: "a"}, {Kind: domain.DiffRemoved, Text: "b"}, {Kind: domain.DiffAdded, Text: "c"}},
		{{Kind: domain.DiffAdded, Text: "a"}, {Kind: domain.DiffAdded, Text: "b"}},
	} {
		if got[i].N != 3-i || !reflect.DeepEqual(got[i].Diff, want) {
			t.Errorf("history[%d] = v%d %+v, want %+v", i, got[i].N, got[i].Diff, want)
		}
	}
}

func TestADiffOfTwoEqualTextsKeepsEveryLine(t *testing.T) {
	got := settings.Diff("a\nb\n", "a\nb\n")
	if len(got) != 2 || got[0].Kind != domain.DiffSame || got[1].Text != "b" {
		t.Errorf("diff = %+v", got)
	}
	if got := settings.Diff("", ""); len(got) != 0 {
		t.Errorf("diff of nothing = %+v", got)
	}
}
