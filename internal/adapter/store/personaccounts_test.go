package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/IniZio/moor/internal/domain"
)

var kai = domain.Account{Surface: domain.SurfaceGitHub, ID: "1234", Login: "kai"}

func TestAnAccountNobodyLinkedHasNoPerson(t *testing.T) {
	s := freshStore(t)
	if p, ok, err := s.PersonOf(context.Background(), kai); err != nil || ok || p != "" {
		t.Fatalf("PersonOf = %q, %v, %v; want none", p, ok, err)
	}
}

func TestAnAccountLinkedToAnotherPersonStaysWithThem(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	at := time.Unix(1000, 0).UTC()
	if err := s.Link(ctx, kai, "kai@example.com", at); err != nil {
		t.Fatal(err)
	}
	renamed := domain.Account{Surface: domain.SurfaceGitHub, ID: "1234", Login: "kai-w"}
	if err := s.Link(ctx, renamed, "mia@example.com", at.Add(time.Hour)); !errors.Is(err, domain.ErrAccountTaken) {
		t.Fatalf("linking another person's account = %v, want ErrAccountTaken", err)
	}
	if p, ok, err := s.PersonOf(ctx, kai); err != nil || !ok || p != "kai@example.com" {
		t.Fatalf("PersonOf = %q, %v, %v; want the person who linked it first", p, ok, err)
	}
	if got, err := s.AccountsOf(ctx, "kai@example.com"); err != nil || len(got) != 1 || got[0] != kai {
		t.Fatalf("AccountsOf = %+v, %v; want the row as it was", got, err)
	}
	if got, err := s.AccountsOf(ctx, "mia@example.com"); err != nil || len(got) != 0 {
		t.Fatalf("the refused person holds %+v, %v", got, err)
	}
}

func TestLinkingTheAccountOneHoldsAgainKeepsItsRow(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	second := domain.Account{Surface: domain.SurfaceGitHub, ID: "99", Login: "kai-work"}
	if err := s.Link(ctx, kai, "kai@example.com", time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, second, "kai@example.com", time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	renamed := domain.Account{Surface: domain.SurfaceGitHub, ID: "1234", Login: "kai-w"}
	if err := s.Link(ctx, renamed, "kai@example.com", time.Unix(30, 0)); err != nil {
		t.Fatal(err)
	}
	got, err := s.AccountsOf(ctx, "kai@example.com")
	if err != nil || len(got) != 2 || got[0] != second || got[1] != renamed {
		t.Fatalf("AccountsOf = %+v, %v; want %v still first and the login GitHub gave last", got, err, second)
	}
}

func TestTheSameNumberOnAnotherSurfaceIsAnotherAccount(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	other := domain.Account{Surface: "slack", ID: kai.ID, Login: "kai"}
	if err := s.Link(ctx, kai, "kai@example.com", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, other, "mia@example.com", time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := s.PersonOf(ctx, kai); p != "kai@example.com" {
		t.Errorf("GitHub 1234 is %q", p)
	}
	if p, _, _ := s.PersonOf(ctx, other); p != "mia@example.com" {
		t.Errorf("slack 1234 is %q", p)
	}
}

func TestAPersonListsTheirAccountsNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	second := domain.Account{Surface: domain.SurfaceGitHub, ID: "99", Login: "kai-work"}
	for _, l := range []struct {
		a  domain.Account
		at int64
	}{{kai, 10}, {second, 20}} {
		if err := s.Link(ctx, l.a, "kai@example.com", time.Unix(l.at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Link(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: "5", Login: "mia"}, "mia@example.com", time.Unix(30, 0)); err != nil {
		t.Fatal(err)
	}
	got, err := s.AccountsOf(ctx, "kai@example.com")
	if err != nil || len(got) != 2 || got[0] != second || got[1] != kai {
		t.Fatalf("AccountsOf = %+v, %v; want %v then %v", got, err, second, kai)
	}
}

func TestOnlyThePersonWhoLinkedAnAccountUnlinksIt(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := s.Link(ctx, kai, "kai@example.com", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Unlink(ctx, "mia@example.com", kai); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another person's unlink = %v, want ErrNotFound", err)
	}
	if _, ok, _ := s.PersonOf(ctx, kai); !ok {
		t.Fatal("another person unlinked the account")
	}
	if err := s.Unlink(ctx, "kai@example.com", kai); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.PersonOf(ctx, kai); ok {
		t.Fatal("the account is still linked")
	}
	if err := s.Unlink(ctx, "kai@example.com", kai); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a second unlink = %v, want ErrNotFound", err)
	}
}

func TestSigningInWithGitHubLeavesALinkAnotherPersonHolds(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	if err := s.Link(ctx, kai, "mia@example.com", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	a := domain.ForgeAccount{Host: "github.com", ID: "1234", Login: "kai"}
	if err := s.SignIn(ctx, a, domain.SealedTokens{Sealed: []byte("x"), KeyID: "k"}, domain.SignInSession{ID: []byte("s1"), Account: a, Started: time.Unix(5, 0), Used: time.Unix(5, 0)}); err != nil {
		t.Fatalf("the sign-in failed: %v", err)
	}
	if p, ok, err := s.PersonOf(ctx, kai); err != nil || !ok || p != "mia@example.com" {
		t.Fatalf("PersonOf = %q, %v, %v; want the person who linked it", p, ok, err)
	}
}

func TestSigningInWithGitHubLinksTheAccountToItsOwnPerson(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	a := domain.ForgeAccount{Host: "github.com", ID: "1234", Login: "kai"}
	if err := s.SignIn(ctx, a, domain.SealedTokens{Sealed: []byte("x"), KeyID: "k"}, domain.SignInSession{ID: []byte("s1"), Account: a, Started: time.Unix(5, 0), Used: time.Unix(5, 0)}); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := s.PersonOf(ctx, kai); err != nil || !ok || p != a.Key() {
		t.Fatalf("PersonOf = %q, %v, %v; want %q", p, ok, err, a.Key())
	}
	a.Login = "kai-w"
	if err := s.SignIn(ctx, a, domain.SealedTokens{Sealed: []byte("x"), KeyID: "k"}, domain.SignInSession{ID: []byte("s2"), Account: a, Started: time.Unix(6, 0), Used: time.Unix(6, 0)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.AccountsOf(ctx, a.Key())
	if err != nil || len(got) != 1 || got[0].Login != "kai-w" {
		t.Fatalf("AccountsOf = %+v, %v; want one row under the new login", got, err)
	}
}

// A person who signed in with GitHub before the accounts table existed is linked by the migration, unless their GitHub
// id is held by people on two hosts, which the migration does not guess between.
func TestAPersonWhoSignedInWithGitHubBeforeTheAccountsTableIsLinked(t *testing.T) {
	ctx := context.Background()
	dsn := schemaDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 87); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('github.com', '1234', 'kai', 'Kai', now()), ('github.com', '5', 'lee', 'Lee', now()), ('ghe.example', '5', 'lee', 'Lee', now())"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, dsn)
	if who, ok, err := s.PersonOf(ctx, kai); err != nil || !ok || who != "github.com/1234" {
		t.Fatalf("GitHub 1234, signed in before the migration, is %q, %v, %v; want its forge person", who, ok, err)
	}
	if who, ok, err := s.PersonOf(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: "5"}); err != nil || ok {
		t.Fatalf("GitHub 5, held on two hosts, is %q, %v, %v; want nobody", who, ok, err)
	}
}
