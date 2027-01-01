package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
)

// maxSaveName is the longest name the More options panel saves a task under, in characters.
const maxSaveName = 80

const (
	msgEmptySave = "Type a prompt to save it."
	msgNameLong  = "The name is at most 80 characters."
	msgBadTime   = "Type the time as 24-hour HH:MM, such as 09:00."
	msgBlankName = "Give the saved task a name."
	msgBadZone   = "That is not a time zone. Use one such as Asia/Hong_Kong."
	msgBadDays   = "Pick the days from the list."
)

// clockPattern is a 24-hour HH:MM. The page checks the time the person types against the same pattern.
const clockPattern = `([01]\d|2[0-3]):([0-5]\d)`

var clockTime = regexp.MustCompile("^" + clockPattern + "$")

// saveDays are the days a schedule can start on: the cron's day-of-week field and the words that say it.
var saveDays = map[string]struct{ cron, words string }{
	"weekdays": {"1-5", "every weekday"},
	"every":    {"*", "every day"},
	"mon":      {"1", "every Monday"},
	"tue":      {"2", "every Tuesday"},
	"wed":      {"3", "every Wednesday"},
	"thu":      {"4", "every Thursday"},
	"fri":      {"5", "every Friday"},
	"sat":      {"6", "every Saturday"},
	"sun":      {"0", "every Sunday"},
}

// composerLines is every sentence the start box's script says, carried on the box so the words live here. {name} marks where
// the script puts what the person typed or picked.
type composerLines struct {
	Note    string            `json:"note"`
	Starts  map[string]string `json:"starts"`
	Days    map[string]string `json:"days"`
	Time    string            `json:"time"`
	Saves   string            `json:"saves"`
	With    string            `json:"savesWith"`
	Empty   string            `json:"empty"`
	Blank   string            `json:"blank"`
	BadTime string            `json:"badTime"`
}

// startLines is composerLines as the attribute the box carries.
func startLines() string {
	days := map[string]string{}
	for k, d := range saveDays {
		days[k] = d.words
	}
	b, _ := json.Marshal(composerLines{
		Note: runNote("{agent}", accessChoice{Clause: "{clause}"}),
		Starts: map[string]string{
			"hand":     "Starts only when someone runs it.",
			"pr":       "Starts on every pull request to {repo}.",
			"schedule": "Starts {days} at {time} on {repo}.",
		},
		Days: days, Time: clockPattern,
		Saves: `Saves "{name}". {when} Nothing runs now.`,
		With:  `Saves "{name}" with {saves}. {when} Nothing runs now.`,
		Empty: msgEmptySave, Blank: msgBlankName, BadTime: msgBadTime,
	})
	return string(b)
}

// savedLineView is the line under the composer after a save: what was saved, how it starts, and where to run it now.
type savedLineView struct {
	Name, Slug, Starts string
	// RunHref and Repo run the saved task now on Repo; RunHref is empty when this portal starts no saved task by hand.
	RunHref, Repo string
}

// startsWords says what starts a saved task, short, as the line after a save does.
func startsWords(f domain.SpecForm) string {
	switch {
	case f.Schedule != nil:
		return saveDayWords(f.Schedule.Cron) + " " + saveTimeOf(f.Schedule.Cron)
	case f.PullRequest:
		return "on every pull request"
	}
	return "by hand"
}

// runVals is what Run now posts: the repository the saved task runs on.
func runVals(repo string) string {
	b, _ := json.Marshal(map[string]string{"input": repo})
	return string(b)
}

func saveDayWords(cron string) string {
	f := strings.Fields(cron)
	for _, d := range saveDays {
		if len(f) == 5 && f[4] == d.cron {
			return d.words
		}
	}
	return cron
}

func saveTimeOf(cron string) string {
	f := strings.Fields(cron)
	if len(f) != 5 {
		return ""
	}
	m, _ := strconv.Atoi(f[0])
	h, _ := strconv.Atoi(f[1])
	return fmt.Sprintf("%02d:%02d", h, m)
}

// readSaveForm reads the More options panel from the posted form, and says in the person's words why it cannot save.
func (s *server) readSaveForm(r *http.Request) (domain.SpecForm, string, string, int) {
	pf := r.PostForm
	refuse := func(why string) (domain.SpecForm, string, string, int) {
		return domain.SpecForm{}, "", why, http.StatusUnprocessableEntity
	}
	prompt := strings.ReplaceAll(strings.TrimSpace(pf.Get("prompt")), "\r\n", "\n")
	if prompt == "" {
		return refuse(msgEmptySave)
	}
	name := cleanName(pf.Get("name"))
	switch {
	case utf8.RuneCountInString(name) > maxSaveName:
		return refuse(msgNameLong)
	case nameSlug(name) == "":
		return refuse(msgNoName)
	}
	repo, why, status := s.startRepo(r.Context(), strings.TrimSpace(pf.Get("repository")))
	if why != "" {
		return domain.SpecForm{}, "", why, status
	}
	f := domain.SpecForm{Prompt: prompt, Repositories: []domain.Repo{repo}}
	if why := runFields(pf, &f); why != "" {
		return refuse(why)
	}
	switch pf.Get("starts") {
	case "pr":
		f.PullRequest = true
	case "schedule":
		sc, why := scheduleOf(pf)
		if why != "" {
			return refuse(why)
		}
		f.Schedule = &sc
	default:
		f.ByHand = true
	}
	return f, name, "", 0
}

// runFields reads the agent and the GitHub access of the run onto f, and says why when either is not one it knows.
func runFields(pf url.Values, f *domain.SpecForm) string {
	if h := strings.TrimSpace(pf.Get("harness")); h != "" {
		if _, err := domain.ParseHarness(h); err != nil {
			return msgBadHarness
		}
		f.Harness = h
	}
	if text := pf.Get("forge"); text != "" {
		if text == repoDefaultValue {
			text = string(domain.ForgeRead)
		}
		forge, err := forgeOf(strings.Split(text, ","))
		if err != nil {
			return err.Error()
		}
		f.Access = forge
	}
	return ""
}

// scheduleOf reads the days, the 24-hour time and the zone the panel posted as one schedule entry.
func scheduleOf(pf url.Values) (domain.ScheduleOn, string) {
	days, ok := saveDays[cmp.Or(pf.Get("days"), "weekdays")]
	if !ok {
		return domain.ScheduleOn{}, msgBadDays
	}
	at := clockTime.FindStringSubmatch(strings.TrimSpace(pf.Get("time")))
	if at == nil {
		return domain.ScheduleOn{}, msgBadTime
	}
	zone := strings.TrimSpace(pf.Get("timezone"))
	if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
		return domain.ScheduleOn{}, msgBadZone
	}
	hour, _ := strconv.Atoi(at[1])
	minute, _ := strconv.Atoi(at[2])
	return domain.ScheduleOn{Cron: fmt.Sprintf("%d %d * * %s", minute, hour, days.cron), Timezone: zone}, ""
}

// createTaskSpec saves the More options panel as version 1 of a new saved task, named as typed. Saving is enabling:
// the task starts as the panel says, and nothing runs now.
func (s *server) createTaskSpec(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return
	}
	form, name, why, status := s.readSaveForm(r)
	if why != "" {
		saveRefusal(w, r, status, why, refusedField(why))
		return
	}
	slug := nameSlug(name)
	file, err := domain.SavedSpecFile(slug)
	if err != nil {
		saveRefusal(w, r, http.StatusUnprocessableEntity, msgNoName, "name")
		return
	}
	text, err := s.deps.SpecForms.Apply("", name, form)
	var invalid *domain.InvalidSettingsError
	if errors.As(err, &invalid) {
		saveRefusal(w, r, http.StatusUnprocessableEntity, notValidText(invalid.Problems), "")
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	by := personOf(r.Context())
	saved, err := s.deps.TaskSpecs.Save(r.Context(), domain.TaskSpecSave{File: file, SettingsSave: domain.SettingsSave{Text: text, Note: "saved from Home", By: by}})
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid):
		saveRefusal(w, r, http.StatusUnprocessableEntity, notValidText(invalid.Problems), "")
		return
	case errors.As(err, &stale):
		saveRefusal(w, r, http.StatusConflict, "\""+name+"\" is already a saved task. Pick another name.", "name")
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	if s.deps.HeldOut != nil {
		s.deps.HeldOut.SpecSaved(r.Context(), file, saved.Version, by, sightOf(r.Context()))
	}
	s.savedReply(w, r, form, name, slug)
}

// savedReply answers a save: a plain post goes to the saved task, and htmx gets the line under the box.
func (s *server) savedReply(w http.ResponseWriter, r *http.Request, form domain.SpecForm, name, slug string) {
	if !isHTMX(r) {
		http.Redirect(w, r, savedTaskURL(slug), http.StatusSeeOther)
		return
	}
	v := savedLineView{Name: name, Slug: slug, Starts: startsWords(form), Repo: form.Repositories[0].String()}
	if s.deps.Run != nil {
		v.RunHref = "/api/task-specs/" + url.PathEscape(name) + "/run"
	}
	w.Header().Set("HX-Trigger", "task-saved")
	render(w, r, http.StatusOK, savedLine(v))
}

// refusedField is the panel field a refusal is about, by the id the page marks invalid; empty when it is about none.
func refusedField(msg string) string {
	switch msg {
	case msgNameLong, msgNoName:
		return "name"
	case msgBadTime, msgBadZone:
		return "time"
	case msgBadDays:
		return "days"
	}
	return ""
}

// saveRefusal answers a refused save in place: the panel's sentence becomes the reason and the field it is about is marked
// invalid, with the panel as it is. A plain post gets the words alone.
func saveRefusal(w http.ResponseWriter, r *http.Request, status int, msg, field string) {
	if !isHTMX(r) {
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	if field != "" {
		b, _ := json.Marshal(map[string]map[string]string{"save-refused": {"field": field}})
		w.Header().Set("HX-Trigger", string(b))
	}
	render(w, r, status, saveRefused(msg, field))
}
