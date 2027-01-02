package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// machinesChanged is the event a row action or Add machine sends the page, so the rows refresh at once.
const machinesChanged = "hosts-changed"

// menuByState is what the row menu offers for each state. Remove follows a revoke, or stands in for it on a
// machine that never joined, which has no link and no tasks.
var menuByState = map[domain.MachineState][]string{
	domain.MachineLinked:   {"Drain", "Disconnect", "Revoke"},
	domain.MachineDraining: {"Resume", "Disconnect", "Revoke"},
	domain.MachineOffline:  {"Revoke"},
	domain.MachineJoining:  {"Revoke", "Remove"},
	domain.MachineRevoked:  {"Remove"},
}

// machineRowView is a machine as one row of the table shows it. Items is empty for a person who did not
// enrol the machine, who sees the row without a menu.
type machineRowView struct {
	ID string
	// Name is the machine's name, or its id before it joined, which Joined says it did not yet.
	Name   string
	Joined bool
	// Class is the state the row is in, for the row's look.
	Class string
	State string
	// Kind is the state's glyph and Tone its colour: warn while draining, off for a machine that takes no tasks.
	Kind, Tone string
	// Detail follows the state word: idle, how long a join command still works, what draining waits for.
	Detail string
	// Update says where the last update the portal offered stands, under the row, and Refused that it failed.
	Update  string
	Refused bool
	Tasks   int
	Build   string
	By      string
	// ByFull is the person's whole name, for the cell's title.
	ByFull string
	You    bool
	Heard  string
	Items  []string
	// Can lists what the host has, the lacks that stop every task first. CanNote speaks for a host that linked and said none.
	Can     []canLineView
	CanNote string
	// CanSays is the one sentence of what the host can do, CanStops that it cannot run a task, and CanFails the lines it fails.
	CanSays  string
	CanStops bool
	CanFails []canLineView
	Slots    slotsView
	// Unit is the host's runner service, which an offline joined host's row names in the commands that find out why.
	// Shell is set when the host has no systemd user manager: its runner stops with the shell and never updates itself.
	Unit  string
	Shell bool
	// Default marks the host work that names none goes to.
	Default bool
}

// slotsView is a host's slots as its row shows them. Show is false until the host has a number to show. Set is true when
// a person's number differs from the one the runner reports, which Reported then says.
type slotsView struct {
	Show     bool
	InUse, N int
	Reported int
	Set      bool
	// ByBox tells what the number counts there: Boxes, or tasks from their start.
	ByBox bool
}

// Counts says what takes a slot of the host.
func (v slotsView) Counts() string {
	if v.ByBox {
		return "Counts Boxes being made or running, a task's and a person's. A task with no Box takes none."
	}
	return "Counts tasks from their start, whether or not they use a Box, and the Boxes people make."
}

// Text is the numbers for a person who cannot change them.
func (v slotsView) Text() string {
	return strconv.Itoa(v.InUse) + " of " + strconv.Itoa(v.N) + " in use"
}

// SetNote is the line that says the number is not the runner's.
func (v slotsView) SetNote() string {
	return "Set here. The runner reports " + strconv.Itoa(v.Reported) + "."
}

func slotsViewOf(m domain.Machine, state domain.MachineState, now time.Time) slotsView {
	n := m.SlotCount()
	if m.Name == "" || state == domain.MachineRevoked || n == 0 {
		return slotsView{}
	}
	return slotsView{Show: true, InUse: m.SlotsInUse(now), N: n, Reported: m.Slots, Set: m.SlotsSet != nil && m.Slots > 0 && m.Slots != n, ByBox: m.Can != nil && m.Can.RoomByBox}
}

// canLineView is one line of hostcheck as the row shows it: yes or no, then the words.
type canLineView struct {
	Mark, Text string
	OK         bool
}

// withCan fills the row's lines of the host check, its one sentence, and the lines the host fails.
func (v *machineRowView) withCan(f domain.HostFacts) {
	v.Can = canLines(f)
	for _, l := range f.Lines() {
		if l.Need == "user service manager" && !l.OK {
			v.Shell = true
		}
	}
	v.CanSays, v.CanStops = f.Summary(), len(f.Stopping()) > 0
	for _, l := range v.Can {
		if !l.OK {
			v.CanFails = append(v.CanFails, l)
		}
	}
}

const runnerOlder = "This host's runner is older and does not report what it can do."

// canLines are the lines of the facts with the lacks that stop every task before the rest, each group in the order of the check.
func canLines(f domain.HostFacts) []canLineView {
	var first, rest []canLineView
	for _, l := range f.Lines() {
		v := canLineView{Mark: "no", Text: l.Text, OK: l.OK}
		if l.OK {
			v.Mark = "yes"
		}
		if !l.OK && l.Stops {
			first = append(first, v)
		} else {
			rest = append(rest, v)
		}
	}
	return append(first, rest...)
}

// machinesView is everything the Machines screen draws. Stamp is the state of the rows the page was drawn
// from, which the stream tells changes against.
type machinesView struct {
	Page  page
	Rows  []machineRowView
	Stamp string
	// Defaults are the choices of the default host.
	Defaults []formChoice
	// Join and Install are the lines that add a host from a shell, empty where this portal serves no real script for
	// them. Without a Join the Add host button asks the portal for a join command with a token, the only way left.
	Join, Install string
}

func (v machineRowView) online() bool {
	return v.Class == "online" || v.Class == "updating" || v.Class == "draining"
}

// machinesLead is the line after the section's name: how many machines, how many online, and how many tasks run.
func machinesLead(rows []machineRowView) string {
	if len(rows) == 0 {
		return "No hosts yet"
	}
	online, running := 0, 0
	for _, r := range rows {
		if r.online() {
			online++
		}
		running += r.Tasks
	}
	return plural(len(rows), "host") + " · " + strconv.Itoa(online) + " online · " + plural(running, "task") + " running"
}

// machinesNote is the Machines entry's count in the section list.
func machinesNote(rows []machineRowView) sectionNote {
	if len(rows) == 0 {
		return sectionNote{}
	}
	online := 0
	for _, r := range rows {
		if r.online() {
			online++
		}
	}
	return sectionNote{Text: strconv.Itoa(online) + " online"}
}

func hasSafe(items []string) bool {
	return slices.ContainsFunc(items, func(i string) bool { return !dangerItem(i) })
}

func hasDanger(items []string) bool { return slices.ContainsFunc(items, dangerItem) }

func displayName(m domain.Machine) string {
	if m.Name == "" {
		return string(m.ID)
	}
	return m.Name
}

// stateLook is the glyph and tone of each state, and the word the row shows for it.
var stateLook = map[string]struct{ kind, tone, word string }{
	"online":   {"working", "", "Online"},
	"updating": {"working", "", "Updating"},
	"draining": {"asleep", "warn", "Draining"},
	"offline":  {"slot", "off", "Offline"},
	"joining":  {"setup", "", "Joining"},
	"revoked":  {"closed", "off", "Revoked"},
}

func machineViewOf(m domain.Machine, person domain.Person, n personNames, now time.Time) machineRowView {
	state := m.State(now)
	v := machineRowView{
		ID: string(m.ID), Name: displayName(m), Joined: m.Name != "", Class: string(state), Update: updateText(m.Update),
		Refused: m.Update.State == domain.UpdateRefused, Tasks: m.Unfinished(), Build: m.Build, Default: m.Default, By: n.label(m.EnrolledBy), ByFull: n.of(m.EnrolledBy), You: m.EnrolledBy == person,
	}
	switch {
	case state == domain.MachineLinked && m.Update.State == domain.UpdateUpdating:
		v.Class = "updating"
	case state == domain.MachineLinked:
		v.Class = "online"
	}
	look := stateLook[v.Class]
	v.Kind, v.Tone, v.State = look.kind, look.tone, look.word
	switch v.Class {
	case "online":
		if m.Unfinished() == 0 {
			v.Kind, v.Detail = "queued", "idle"
		}
	case "draining":
		v.Detail = "takes no new ones"
		if n := m.Unfinished(); n > 0 {
			v.Detail = "finishes " + plural(n, "task") + ", takes no new ones"
		}
	case "joining":
		v.Detail = joinLeft(m.JoinExpiresAt, now)
	}
	switch {
	case v.online():
		v.Heard = "now"
	case !m.HeardAt.IsZero():
		v.Heard = ago(now, m.HeardAt)
	}
	if v.You {
		v.Items = menuByState[state]
	}
	v.Slots = slotsViewOf(m, state, now)
	v.Unit = offlineUnit(m, state)
	switch {
	case m.Can != nil:
		v.withCan(*m.Can)
	case !m.HeardAt.IsZero():
		v.CanNote = runnerOlder
	}
	return v
}

// offlineUnit is the runner service of a joined host that is offline, the one its row sends a person to read the log of.
func offlineUnit(m domain.Machine, state domain.MachineState) string {
	if state != domain.MachineOffline || m.Name == "" {
		return ""
	}
	return domain.RunnerUnit(string(m.ID))
}

// joinLeft says how long the join command of a machine that has not joined still works.
func joinLeft(until, now time.Time) string {
	left := until.Sub(now)
	switch {
	case until.IsZero():
		return ""
	case left <= 0:
		return "its command has expired"
	case left < 2*time.Minute:
		return "its command works for 1 more minute"
	}
	return "its command works for " + strconv.Itoa(int(left.Minutes())) + " more minutes"
}

// updateText words the row's update as what the runner does: it waits for the starts in flight, never for running
// tasks, which carry on through its restart.
func updateText(u domain.MachineUpdate) string {
	switch {
	case u.State == domain.UpdateUpdating:
		return "Updating to " + u.Build + ". Its tasks keep running; it takes new ones once it restarts."
	case u.State == domain.UpdateRefused && strings.Contains(u.Reason, domain.RunnerNoService):
		return "Not updated to " + u.Build + ": this runner runs outside a service manager. Update by hand: stop the runner and paste the Add host line again."
	case u.State == domain.UpdateRefused && u.Build != "":
		return "Not updated to " + u.Build + ": " + u.Reason + ". It is offered again when the host next links."
	}
	return u.Reason
}

func gone(v machineRowView) int {
	if v.Class == string(domain.MachineOffline) || v.Class == string(domain.MachineRevoked) {
		return 1
	}
	return 0
}

func machineViews(ms []domain.Machine, person domain.Person, n personNames, now time.Time) []machineRowView {
	out := make([]machineRowView, len(ms))
	for i, m := range ms {
		out[i] = machineViewOf(m, person, n, now)
	}
	// A machine that is not offline or revoked lists first, so one just made is near the top; the rest keep their order.
	slices.SortStableFunc(out, func(a, b machineRowView) int { return cmp.Compare(gone(a), gone(b)) })
	return out
}

// stampOf names what the rows show, so it changes when a row would look different and not when only the
// clock moved.
func stampOf(rows any) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%+v", rows))
	return hex.EncodeToString(sum[:8])
}

func (s *server) machineRows(ctx context.Context, person domain.Person) ([]machineRowView, error) {
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	return machineViews(ms, person, s.enrollers(ctx, ms), s.now()), nil
}

func (s *server) enrollers(ctx context.Context, ms []domain.Machine) personNames {
	ps := make([]domain.Person, len(ms))
	for i, m := range ms {
		ps[i] = m.EnrolledBy
	}
	return s.namesOf(ctx, ps...)
}

func (s *server) machinesPage(w http.ResponseWriter, r *http.Request) {
	ms, err := s.deps.Machines.Machines(r.Context())
	if err != nil {
		serverError(w, r, fmt.Errorf("list hosts: %w", err))
		return
	}
	rows := machineViews(ms, personOf(r.Context()), s.enrollers(r.Context(), ms), s.now())
	render(w, r, http.StatusOK, machinesScreen(machinesView{
		Page: s.settingsPageData(r), Rows: rows, Stamp: stampOf(rows), Defaults: defaultChoices(ms), Join: s.joinLine(), Install: s.installLine(),
	}))
}

// machineEvents serves GET /api/hosts/events. since is the stamp the page was drawn with, so a change
// between drawing the page and opening the stream is told at once.
func (s *server) machineEvents(w http.ResponseWriter, r *http.Request) {
	sess, err := openStream(w, r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	person := personOf(r.Context())
	stamp := func(ctx context.Context) (string, error) {
		rows, err := s.machineRows(ctx, person)
		return stampOf(rows), err
	}
	s.newFeed(sess, "hosts", r.URL.Query().Get("since"), 0, stamp).run(r.Context(), "host events")
}

// ownRow reads the row the path names for the signed-in person. A machine the person did not enrol is
// refused, since the menu and its questions are only theirs.
func (s *server) ownRow(w http.ResponseWriter, r *http.Request) (machineRowView, bool) {
	m, err := s.deps.Machines.Machine(r.Context(), domain.RunnerID(chi.URLParam(r, "id")))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
		return machineRowView{}, false
	case err != nil:
		serverError(w, r, err)
		return machineRowView{}, false
	case m.EnrolledBy != personOf(r.Context()):
		refusal(w, r, http.StatusForbidden, msgNotEnroller)
		return machineRowView{}, false
	}
	return machineViewOf(m, personOf(r.Context()), s.namesOf(r.Context(), m.EnrolledBy), s.now()), true
}

// machineMenu answers with the actions cell of a row, which is how Keep puts the menu back.
func (s *server) machineMenu(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.ownRow(w, r); ok {
		render(w, r, http.StatusOK, actionsCell(v))
	}
}

// askMachine answers with the question that replaces the menu, "Revoke build-1?" with Revoke and Keep.
func (s *server) askMachine(w http.ResponseWriter, r *http.Request) {
	v, ok := s.ownRow(w, r)
	if !ok {
		return
	}
	verb, known := askVerbs[r.URL.Query().Get("verb")]
	switch {
	case !known:
		http.NotFound(w, r)
	case !slices.Contains(v.Items, verb):
		refusal(w, r, http.StatusConflict, notOffered[verb])
	default:
		render(w, r, http.StatusOK, confirmCell(v, verb))
	}
}

// askVerbs are the menu items that ask first, by the word the question's route carries.
var askVerbs = map[string]string{"revoke": "Revoke", "remove": "Remove"}

// notOffered is what a person is told when they ask for an item that the machine's state does not offer.
var notOffered = map[string]string{"Revoke": "This host is already revoked.", "Remove": msgNotRevoked}

// actedText says what a row action did, in the words of the Machines screen.
func actedText(a domain.MachineAction, acted domain.MachineActed) string {
	name := displayName(acted.Machine)
	switch a {
	case domain.Drain:
		return name + " is draining. Its running tasks finish. It takes no new ones."
	case domain.Resume:
		return name + " is taking tasks again."
	case domain.Disconnect:
		return "Link to " + name + " closed. It may reconnect at once. Its tasks keep running."
	case domain.Revoke:
		return revokedText(name, acted.Failed)
	case domain.Remove:
		return name + " removed."
	}
	return ""
}

func revokedText(name string, failed int) string {
	switch failed {
	case 0:
		return name + " revoked."
	case 1:
		return name + " revoked. Its 1 running task failed with the reason \"host revoked\"."
	}
	return fmt.Sprintf("%s revoked. Its %d running tasks failed with the reason \"host revoked\".", name, failed)
}

// machineStrong sets a linked machine that takes tasks in the strong face; the others are muted.
func machineStrong(v machineRowView) bool { return v.Joined && v.Tone != "off" }

// machineStatePart lets a state with a sentence after it wrap on its own line; a lone state word sits beside the time.
func machineStatePart(v machineRowView) string {
	if v.Detail != "" {
		return "line"
	}
	return "meta"
}
