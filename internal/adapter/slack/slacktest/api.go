package slacktest

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// apiError is the error code of an answer, and for missing_argument the argument it names.
type apiError struct{ code, arg string }

func (e apiError) Error() string { return e.code }

func fail(code string) error { return apiError{code: code} }

func missing(arg string) error { return apiError{code: "missing_argument", arg: arg} }

// Failure is an answer a test makes a method give instead of its own. Error is the error code; Status is the HTTP
// status, 200 when zero; RetryAfter is the Retry-After header in seconds, left out when zero.
type Failure struct {
	Error      string
	Status     int
	RetryAfter int
}

// Fail makes the next call to method answer with fl and do nothing else; the call after it is served as usual. Each
// call to Fail adds one failure, which the calls take in order.
func (f *Fake) Fail(method string, fl Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fails[method] = append(f.fails[method], fl)
}

// FailOnce makes the next call to method answer with the error code, and only that one.
func (f *Fake) FailOnce(method, code string) { f.Fail(method, Failure{Error: code}) }

// RateLimitOnce makes the next call to method answer 429 with a Retry-After of seconds, as Slack does past a rate limit.
func (f *Fake) RateLimitOnce(method string, seconds int) {
	f.Fail(method, Failure{Error: "ratelimited", Status: http.StatusTooManyRequests, RetryAfter: seconds})
}

// Hold makes the next call to method wait, unanswered, until release is called, as a slow Slack does. Calling release
// more than once is safe; a test releases it before the fake closes.
func (f *Fake) Hold(method string) (release func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	f.holds[method] = append(f.holds[method], gate)
	f.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

func (f *Fake) takeHold(method string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	queue := f.holds[method]
	if len(queue) == 0 {
		return nil
	}
	f.holds[method] = queue[1:]
	return queue[0]
}

// args are the arguments of a request, read from its JSON body, its form or its query.
type args map[string]any

func (a args) str(name string) string {
	switch v := a[name].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func (a args) has(name string) bool {
	v, ok := a[name]
	return ok && v != nil && v != ""
}

// blocks reads the blocks argument as the JSON array it is: given as text in a form and as an array in JSON.
func (a args) blocks() (string, error) {
	if !a.has("blocks") {
		return "", nil
	}
	raw, ok := a["blocks"].(string)
	if !ok {
		b, _ := json.Marshal(a["blocks"])
		raw = string(b)
	}
	var list []any
	if json.Unmarshal([]byte(raw), &list) != nil {
		return "", fail("invalid_blocks_format")
	}
	return raw, nil
}

type handler struct {
	scope string
	run   func(f *Fake, a args) (map[string]any, error)
}

func (f *Fake) handlers() map[string]handler {
	return map[string]handler{
		"auth.test":             {"", (*Fake).authTest},
		"chat.postMessage":      {"chat:write", (*Fake).postMessage},
		"chat.update":           {"chat:write", (*Fake).update},
		"chat.postEphemeral":    {"chat:write", (*Fake).postEphemeral},
		"reactions.add":         {"reactions:write", (*Fake).addReaction},
		"users.info":            {"users:read", (*Fake).userInfo},
		"conversations.info":    {"", (*Fake).conversationInfo},
		"apps.connections.open": {"connections:write", (*Fake).openConnection},
	}
}

// parse reads a request's arguments. A JSON body must be an object, and its token is only the header's; a form's token
// may be a field.
func parse(r *http.Request) (args, string, error) {
	a := args{}
	for k, v := range r.URL.Query() {
		a[k] = v[0]
	}
	token := bearer(r)
	if r.Method != http.MethodPost {
		return a, token, nil
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch media {
	case "application/json":
		return a, token, readJSON(r, a)
	case "application/x-www-form-urlencoded":
		_ = r.ParseForm()
		for k, v := range r.PostForm {
			a[k] = v[0]
		}
		if form := r.PostForm.Get("token"); token == "" {
			token = form
		}
		return a, token, nil
	}
	return nil, "", fail("invalid_post_type")
}

func readJSON(r *http.Request, a args) error {
	raw, _ := io.ReadAll(r.Body)
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fail("invalid_json")
	}
	obj, ok := doc.(map[string]any)
	if !ok {
		return fail("json_not_object")
	}
	for k, v := range obj {
		a[k] = v
	}
	return nil
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// authorize checks the token: present, known, not revoked, and of the type the method takes.
func (f *Fake) authorize(method, token string) error {
	app := method == "apps.connections.open"
	switch {
	case token == "":
		return fail("not_authed")
	case token != BotToken && token != AppToken:
		return fail("invalid_auth")
	case f.revoked[token]:
		return fail("token_revoked")
	case (token == AppToken) != app:
		return fail("not_allowed_token_type")
	}
	return nil
}

func (f *Fake) serveAPI(w http.ResponseWriter, r *http.Request) {
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	if gate := f.takeHold(method); gate != nil {
		<-gate
	}
	a, token, err := parse(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	call := Call{Method: method, Token: token, Args: map[string]any(a), Status: http.StatusOK}
	delete(call.Args, "token")
	status, header, doc := f.answer(method, a, token, err)
	call.Status, call.OK = status, doc["ok"] == true
	call.Error, _ = doc["error"].(string)
	f.calls = append(f.calls, call)
	for k, v := range header {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(doc)
}

// answer is the status, headers and document of the answer to a request.
func (f *Fake) answer(method string, a args, token string, parseErr error) (int, map[string]string, map[string]any) {
	h, known := f.handlers()[method]
	if !known {
		return http.StatusOK, nil, errDoc(fail("unknown_method"))
	}
	err := parseErr
	if err == nil {
		err = f.authorize(method, token)
	}
	if err == nil {
		if fl, ok := f.takeFailure(method); ok {
			return failureAnswer(fl)
		}
		err = f.requireScope(method, h.scope)
	}
	if err != nil {
		return http.StatusOK, nil, errDoc(err)
	}
	doc, err := h.run(f, a)
	if err != nil {
		return http.StatusOK, nil, errDoc(err)
	}
	doc["ok"] = true
	return http.StatusOK, nil, doc
}

func (f *Fake) requireScope(method, scope string) error {
	held := f.scopes
	if method == "apps.connections.open" {
		held = f.appScopes
	}
	if scope != "" && !f.hasScope(held, scope) {
		return fail("missing_scope")
	}
	return nil
}

func (f *Fake) takeFailure(method string) (Failure, bool) {
	queue := f.fails[method]
	if len(queue) == 0 {
		return Failure{}, false
	}
	f.fails[method] = queue[1:]
	return queue[0], true
}

func failureAnswer(fl Failure) (int, map[string]string, map[string]any) {
	status := fl.Status
	if status == 0 {
		status = http.StatusOK
	}
	var header map[string]string
	if fl.RetryAfter > 0 {
		header = map[string]string{"Retry-After": strconv.Itoa(fl.RetryAfter)}
	}
	return status, header, errDoc(fail(fl.Error))
}

func errDoc(err error) map[string]any {
	var e apiError
	_ = errors.As(err, &e)
	doc := map[string]any{"ok": false, "error": e.code}
	if e.arg != "" {
		doc["arg"] = e.arg
	}
	return doc
}
