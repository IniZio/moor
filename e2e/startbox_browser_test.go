//go:build browser

package e2e

import (
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// startBoxRig is a portal whose Home and Tasks pages draw the start box for a person whose default agent lacks a key,
// and a browser signed in as Mia.
type startBoxRig struct {
	t    *testing.T
	addr string
	ab   func(args ...string) string
}

func newStartBoxRig(t *testing.T) *startBoxRig {
	t.Helper()
	fakeURL, keyFile := fakeGitHub(t, t.TempDir(), "-installed", "example-org/shop-web")
	pt := &portal{bin: build(t, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t)}
	pt.start(t)
	pt.saveSettings(t, strings.Replace(modelDoc+appCredentials(fakeURL), "harness: standin", "harness: claude", 1), appSecrets(t, keyFile))
	session := "startbox-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("set", "viewport", "1280", "800")
	return &startBoxRig{t: t, addr: pt.addr, ab: ab}
}

func (r *startBoxRig) open(path string) {
	r.ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+r.addr+path)
}

func (r *startBoxRig) eval(js string, into any) {
	r.t.Helper()
	must(r.t, json.Unmarshal([]byte(r.ab("eval", js)), into))
}

func (r *startBoxRig) until(what, js string) {
	r.t.Helper()
	eventually(r.t, 15*time.Second, what, func() bool {
		var ok bool
		r.eval(js, &ok)
		return ok
	})
}

// said is what the start box shows, sentence by sentence, as a person fills it in.
type said struct {
	Panel, Hand, PR, Schedule, Bad, Invalid, Note, Need, Set string
}

// drive fills the box as a person does and reports each sentence it shows. With swap it first puts the box in again
// through htmx, the way a page update does.
func (r *startBoxRig) drive(swap bool) said {
	r.t.Helper()
	var s said
	r.eval(strings.ReplaceAll(`(() => {
		if (SWAP) {
			const box = document.querySelector('.mo-sf-stack');
			htmx.swap(box, box.outerHTML, { swapStyle: 'outerHTML' }, { contextElement: box });
		}
		const f = document.getElementById('newtask');
		const set = (el, value, type) => { el.value = value; el.dispatchEvent(new Event(type, { bubbles: true })); };
		const sum = () => document.getElementById('sf-sum').textContent;
		const out = {};
		set(f.elements.namedItem('prompt'), 'Fix the broken links in the docs', 'input');
		document.querySelector('.mo-sf-more').click();
		out.Panel = String(!document.getElementById('sfpanel').hidden);
		out.Hand = sum();
		f.querySelector('[name=starts][value=pr]').click();
		out.PR = sum();
		f.querySelector('[name=starts][value=schedule]').click();
		set(f.elements.namedItem('days'), 'mon', 'change');
		set(f.elements.namedItem('time'), '06:30', 'input');
		out.Schedule = sum();
		set(f.elements.namedItem('time'), '6:3', 'input');
		out.Bad = document.getElementById('sf-save').title;
		out.Invalid = f.elements.namedItem('time').getAttribute('aria-invalid');
		set(f.elements.namedItem('time'), '06:30', 'input');
		f.querySelector('[name=starts][value=hand]').click();
		const note = document.getElementById('sfnote');
		const agent = f.elements.namedItem('harness');
		agent.selectedIndex = agent.options.length - 1;
		agent.dispatchEvent(new Event('change', { bubbles: true }));
		out.Note = note ? note.textContent.trim() : '';
		agent.selectedIndex = 0;
		agent.dispatchEvent(new Event('change', { bubbles: true }));
		out.Need = note?.querySelector('.mo-key-warn [data-need]')?.textContent ?? '';
		out.Set = note?.querySelector('.mo-key-warn a')?.getAttribute('href') ?? '';
		return out;
	})()`, "SWAP", strconv.FormatBool(swap)), &s)
	return s
}

// The start box says what a run and a save will do, and keeps saying it on Home and on Tasks after htmx swaps the box in
// again. A save the server refuses keeps the panel and puts the person on the field it names. A saved one clears the box,
// closes the panel and offers to run the saved task, which then reads as running.
func TestTheStartBoxSpeaksAndSavesAfterHtmxSwapsItInAgain(t *testing.T) {
	r := newStartBoxRig(t)
	want := said{
		Panel:    "true",
		Hand:     `Saves "Fix the broken links" with read access. Starts only when someone runs it. Nothing runs now.`,
		PR:       `Saves "Fix the broken links" with read access. Starts on every pull request to example-org/shop-web. Nothing runs now.`,
		Schedule: `Saves "Fix the broken links" with read access. Starts every Monday at 06:30 on example-org/shop-web. Nothing runs now.`,
		Bad:      "Type the time as 24-hour HH:MM, such as 09:00.",
		Invalid:  "true",
		Note:     "grok, starts with this repository's usual GitHub access. Never merges.",
		Need:     "claude needs your own model key.",
		Set:      "/settings/keys?set=model",
	}
	r.open("/")
	if before := r.drive(false); before != want {
		t.Errorf("Home's box says %+v, want %+v", before, want)
	}
	r.open("/tasks")
	onTasks := r.drive(true)
	onTasks.Note, onTasks.Need, onTasks.Set = want.Note, want.Need, want.Set
	if onTasks != want {
		t.Errorf("Tasks' box, swapped in again, says %+v, want %+v", onTasks, want)
	}
	r.open("/")
	if after := r.drive(true); after != want {
		t.Errorf("Home's box, swapped in again, says %+v, want %+v", after, want)
	}

	var refused struct{ Said, Focus, Panel string }
	r.eval(`(() => {
		const f = document.getElementById('newtask');
		const agent = f.elements.namedItem('harness');
		agent.selectedIndex = agent.options.length - 1;
		agent.dispatchEvent(new Event('change', { bubbles: true }));
		f.elements.namedItem('name').value = '!!!';
		f.elements.namedItem('name').dispatchEvent(new Event('input', { bubbles: true }));
		document.getElementById('sf-save').click();
		return true;
	})()`, new(bool))
	r.until("the refusal", `document.getElementById('sf-sum').hasAttribute('data-bad')`)
	r.eval(`({ Said: document.getElementById('sf-sum').textContent, Focus: document.activeElement.id, Panel: String(!document.getElementById('sfpanel').hidden) })`, &refused)
	if refused.Said != "Give it a name with at least one letter (a to z) or digit." || refused.Focus != "sf-name" || refused.Panel != "true" {
		t.Errorf("a refused save shows %+v, want the reason, the focus in Name and the panel open", refused)
	}
	var saved struct{ Panel, Prompt, Focus, State string }
	r.eval(`(() => {
		const name = document.getElementById('sf-name');
		name.value = 'Check links';
		name.dispatchEvent(new Event('input', { bubbles: true }));
		document.getElementById('sf-save').click();
		return true;
	})()`, new(bool))
	r.until("the saved line", `!!document.querySelector('#savelive .mo-sf-settled:not(.htmx-added) .mo-sf-settled-name')`)
	r.eval(`({ Panel: String(!document.getElementById('sfpanel').hidden), Prompt: document.getElementById('newtask').elements.namedItem('prompt').value, Focus: document.activeElement.className.includes('mo-sf-more') ? 'More options' : document.activeElement.className, State: document.getElementById('sf-state').textContent })`, &saved)
	if saved.Panel != "false" || saved.Prompt != "" || saved.Focus != "More options" || saved.State != "nothing ran" {
		t.Errorf("a saved task leaves %+v, want the panel closed, the prompt clear, the focus on More options and nothing run", saved)
	}
	r.ab("eval", `document.querySelector('#savelive [hx-post]').click()`)
	r.until("the saved task running", `document.getElementById('sf-state').textContent === 'running now'`)
	var button bool
	r.eval(`!!document.querySelector('#savelive [hx-post]')`, &button)
	if button {
		t.Errorf("after Run now the line still offers Run now")
	}
}
