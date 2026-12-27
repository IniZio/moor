package yamlfile

import (
	"github.com/invopop/jsonschema"

	"github.com/IniZio/moor/internal/domain"
)

// The structs below describe the two documents the editor offers hints for. Their json tags are the YAML keys and
// their jsonschema_description tags are the hover text; the parser stays the authority, and schema_test.go holds the
// two together.

// SettingsSchema is the JSON Schema of the settings document.
func SettingsSchema() *jsonschema.Schema { return reflect(&settingsDoc{}) }

// TaskSpecSchema is the JSON Schema of a task spec file.
func TaskSpecSchema() *jsonschema.Schema { return reflect(&specDoc{}) }

// RepoSpecSchema is the JSON Schema of a repository spec.
func RepoSpecSchema() *jsonschema.Schema { return reflect(&repoSpecDoc{}) }

func reflect(v any) *jsonschema.Schema {
	r := &jsonschema.Reflector{DoNotReference: true, ExpandedStruct: true, Anonymous: true}
	return r.Reflect(v)
}

type settingsDoc struct {
	Harness           string                `json:"harness,omitempty" jsonschema_description:"The agent a task runs, such as claude or grok: 1 to 32 of a-z, 0-9 and -. Leave it out for claude." jsonschema:"pattern=^[a-z0-9][a-z0-9-]{0,31}$"`
	SessionDays       int                   `json:"session_days,omitempty" jsonschema_description:"A task's saved agent session is kept this many days after it was last saved, whatever the task's state, then removed with its files, and a task reopened after that starts from the page's text. 1 to 365; leave it out, or write 0, for 30. A file no saved session names is removed once it is a day old. A session only grows, so a save never writes bytes equal to a file superseded a day ago. A portal with no blob store saves no session." jsonschema:"minimum=0,maximum=365,default=30"`
	Experiments       map[string]experiment `json:"experiments,omitempty" jsonschema_description:"A/B tests. Each new task that leaves the field to these settings runs one arm, picked by weight from its id; its lock records the arm under the test's name. Remove the entry to end the test; tasks already started keep their arm."`
	HeldOut           heldOutDoc            `json:"held_out,omitempty" jsonschema_description:"The cases a home change is tried on after it merges: the new home against the one before, in the background. A loss opens a pull request on the home that reverts the change. Merging never waits for it."`
	ProtectedBranches []string              `json:"protected_branches,omitempty" jsonschema_description:"Branch patterns no task may push to, besides a repository's default branch. * is text within one segment, ** is any segments. Leave the key out for the built-in list, or write [] to protect the default branch alone."`
	PresetHosts       []presetHost          `json:"preset_hosts,omitempty" jsonschema_description:"Host groups a task reads with no rule of yours: package registries, system package repositories, toolchain downloads. Leave the key out for every group, write [] for none."`
	Credentials       map[string]credential `json:"credentials,omitempty" jsonschema_description:"GitHub Apps the product acts as. A key is never here: set it under Connections in Settings. A rule names a key set there by its name alone."`
	Rules             map[string]ruleDoc    `json:"rules,omitempty" jsonschema_description:"Named rules for hosts a task may reach: what is allowed, what asks first, and which key is put into a request."`
}

type experiment struct {
	Field string         `json:"field" jsonschema_description:"The lock field the test sets. harness, the agent a task runs, is the one there is so far." jsonschema:"enum=harness"`
	Arms  map[string]int `json:"arms" jsonschema_description:"Each value the field takes, such as an agent name, and its weight of 1 to 100. Two arms or more." jsonschema:"minProperties=2"`
}

type heldOutDoc struct {
	Recent int           `json:"recent,omitempty" jsonschema_description:"How many of each saved task's newest real runs, on repositories other than the one the change came from, join the cases. Leave it out for none." jsonschema:"minimum=0,maximum=20"`
	Cases  []heldOutCase `json:"cases,omitempty" jsonschema_description:"Fixed cases, such as a fixture repository: each a saved task and the input a Run of it takes."`
}

type heldOutCase struct {
	Spec  string `json:"spec" jsonschema_description:"The name of a saved task."`
	Input string `json:"input" jsonschema_description:"What a Run of the saved task takes: a repository, or a pull request link for a saved task that starts on pull requests."`
}

type presetHost string

func (presetHost) JSONSchema() *jsonschema.Schema {
	groups := domain.PresetGroups()
	enum := make([]any, len(groups))
	for i, g := range groups {
		enum[i] = string(g)
	}
	return &jsonschema.Schema{Type: "string", Enum: enum, Description: "A preset host group."}
}

// credential is a GitHub App.
type credential struct{}

func (credential) JSONSchema() *jsonschema.Schema {
	return withDesc(obj(props{{"github_app", githubApp()}}, "github_app"), "A GitHub App the product mints a token from per task, limited to the task's repository. Its private key and webhook secret are github/private_key and github/webhook_secret, set under Connections in Settings.")
}

func githubApp() *jsonschema.Schema {
	return withDesc(obj(props{
		{"app_id", &jsonschema.Schema{Type: "integer", Minimum: "1", Description: "The number of the GitHub App."}},
		{"api_url", &jsonschema.Schema{Type: "string", Description: "The API address of a GitHub Enterprise server. Leave out for github.com."}},
	}, "app_id"), "GitHub App settings.")
}

type ruleDoc struct {
	Hosts            []string          `json:"hosts" jsonschema_description:"Hosts the rule covers, as host or host:port. A leading *. matches subdomains."`
	Credential       string            `json:"credential,omitempty" jsonschema_description:"A GitHub App under credentials, or the name of a key NAME/value set under Connections in Settings. Goes with inject."`
	Inject           inject            `json:"inject,omitempty" jsonschema_description:"How the key is put into a request. Goes with credential."`
	Allow            access            `json:"allow" jsonschema_description:"* for any request, or entries such as \"GET /**\" or \"GET|POST /repos/{repo}/pulls\"."`
	Ask              []string          `json:"ask,omitempty" jsonschema_description:"Entries that wait for a person's yes before they go through."`
	BoxEnv           map[string]string `json:"box_env,omitempty" jsonschema_description:"Environment variables set in the task. A value of placeholder stands for what the rule puts into a request."`
	GraphQLMutations []string          `json:"graphql_mutations,omitempty" jsonschema_description:"GraphQL mutations a task may make with POST /graphql. On a host other than GitHub's API, a rule with this key, also when it is empty, lets through only a JSON POST to /graphql, and moor refuses a mutation in it that is not listed. Requests to GitHub's API are always read, and merging there is refused whatever this says."`
}

type access struct{}

func (access) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Description: "* for any request, or a list of entries.",
		OneOf: []*jsonschema.Schema{
			{Type: "string", Const: "*"},
			{Type: "array", MinItems: ptr(uint64(1)), Items: &jsonschema.Schema{Type: "string"}},
		},
	}
}

type inject struct{}

func (inject) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Description: "{header, form} puts the secret into a header; {basic_user} sends it as the password of that user.",
		OneOf: []*jsonschema.Schema{
			obj(props{
				{"header", &jsonschema.Schema{Type: "string", Description: "The header name, such as Authorization."}},
				{"form", &jsonschema.Schema{Type: "string", Description: "The header value, with {secret} where the secret goes, such as \"Bearer {secret}\"."}},
			}, "header", "form"),
			obj(props{{"basic_user", &jsonschema.Schema{Type: "string", Description: "The user name, with no colon."}}}, "basic_user"),
		},
	}
}

type repoSpecDoc struct {
	Hosts    []repoHostDoc         `json:"hosts,omitempty" jsonschema_description:"Hosts this repository's tasks may reach with no key. A host alone allows GET and HEAD; host: [entries] names methods and paths, such as \"GET /releases/**\". On a host an org rule lists paths for with no key, the entries add to that rule's; a host an org rule adds a key to is refused."`
	EtcHosts map[string]string     `json:"etc_hosts,omitempty" jsonschema_description:"Names written to /etc/hosts for the task. The address is an IP address, or box for the task's own address."`
	Setup    string                `json:"setup,omitempty" jsonschema_description:"The setup command, on one line. There is no default: leave it out until a working recipe is known. It runs once per work tree, before the agent starts." jsonschema:"pattern=^[^\\r\\n]*$"`
	Secrets  map[string]repoSecret `json:"secrets,omitempty" jsonschema_description:"Keys for this repository alone, by name, each with the hosts it is sent to. Their values are set on the repository's Keys tab, never in this text."`
	Read     []string              `json:"read,omitempty" jsonschema_description:"Extra repositories added to the read set, as host/owner/name, fetched read only. The GitHub App must be installed on each." jsonschema:"pattern=^[^/ ]+\\.[^/ ]+/[^/ ]+/[^/ ]+$"`
	Prompts  *promptsDoc           `json:"prompts,omitempty" jsonschema_description:"What a prompt started on this repository starts with. Leave out for read only."`
	Tools    []toolDoc             `json:"tools,omitempty" jsonschema_description:"At most one tool server the agent loads at every task start on this repository. It runs in the Box from the work tree and speaks MCP on its standard input and output. It cannot see the agent's key or the task's token." jsonschema:"maxItems=1"`
	Slack    slackDoc              `json:"slack,omitempty" jsonschema_description:"The Slack channel, by id or #name, where a prompt to moor starts a task on this repository, and where saved tasks with notify: [slack] tell this repository's new rows to fix or check in. Write {channel: \"#name\", default: true} to make this repository the one a new thread in that channel starts on with no question; with no default, or with two repositories marked, a channel that names several repositories asks which. Leave it out to start nothing from Slack and post nothing."`
}

type toolDoc struct {
	Name string `json:"name" jsonschema:"required,pattern=^[a-z0-9][a-z0-9-]*$,maxLength=40" jsonschema_description:"The tool server's name: lower-case letters, digits and hyphens, not moor."`
	Run  string `json:"run" jsonschema:"required,pattern=^[^\\r\\n]*$,maxLength=1000" jsonschema_description:"One shell line that starts the server, such as a command the setup line installed."`
}

type promptsDoc struct {
	Permissions *promptPermissions `json:"permissions,omitempty" jsonschema_description:"What a prompt may do on GitHub. Leave out for read only."`
}

type promptPermissions struct {
	Forge promptForgeDoc `json:"forge,omitempty" jsonschema_description:"GitHub access a prompt on this repository starts with. List only \".\"; leave it out for read. \".\": [] gives none."`
}

type promptForgeDoc struct{}

func (promptForgeDoc) JSONSchema() *jsonschema.Schema {
	return obj(props{{".", forgeActions()}})
}

type slackDoc struct{}

func (slackDoc) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		OneOf: []*jsonschema.Schema{
			{Type: "string"},
			obj(props{
				{"channel", &jsonschema.Schema{Type: "string", Description: "The channel, by id or #name."}},
				{"default", &jsonschema.Schema{Type: "boolean", Description: "true makes this repository the one a new thread in the channel starts on with no question, unless the line names another repository."}},
			}, "channel"),
		},
	}
}

type repoHostDoc struct{}

func (repoHostDoc) JSONSchema() *jsonschema.Schema {
	entries := &jsonschema.Schema{Type: "array", MinItems: ptr(uint64(1)), Items: &jsonschema.Schema{Type: "string"}}
	return &jsonschema.Schema{
		Description: "A host, or a host with the entries it allows.",
		OneOf: []*jsonschema.Schema{
			{Type: "string"},
			{Type: "object", MinProperties: ptr(uint64(1)), MaxProperties: ptr(uint64(1)), AdditionalProperties: entries},
		},
	}
}

type repoSecret struct {
	Hosts []string          `json:"hosts" jsonschema_description:"Hosts the key is sent to, as host or host:port. A leading *. matches subdomains."`
	Send  inject            `json:"send" jsonschema_description:"How the key is put into a request."`
	Allow access            `json:"allow" jsonschema_description:"* for any request, or entries such as \"GET /**\"."`
	Ask   []string          `json:"ask,omitempty" jsonschema_description:"Entries that wait for a person's yes before they go through."`
	Env   map[string]string `json:"env,omitempty" jsonschema_description:"Environment variables set in the task. A value of secret stands for the key's placeholder."`
}

type specDoc struct {
	Name         string       `json:"name" jsonschema_description:"What people call this saved task."`
	Repositories []string     `json:"repositories,omitempty" jsonschema_description:"Repositories it may run on, as owner/name. Leave out for every repository in Settings."`
	On           onDoc        `json:"on" jsonschema_description:"What starts a run: pull requests, a schedule, or a person with Run."`
	Concurrency  concurrency  `json:"concurrency,omitempty" jsonschema_description:"What happens when a run starts while another one is still going."`
	Boxes        int          `json:"boxes,omitempty" jsonschema_description:"How many Boxes a run holds at once, from 1 to 4. Leave out for one." jsonschema:"minimum=1,maximum=4"`
	Permissions  *permissions `json:"permissions,omitempty" jsonschema_description:"What its runs may do on GitHub and which hosts they may reach. Leave out for nothing."`
	Prompt       string       `json:"prompt" jsonschema_description:"What the agent is asked to do. ${{ … }} is filled in for each run."`
	Review       string       `json:"review,omitempty" jsonschema_description:"What the agent checks in its own work before it ends."`
	Harness      string       `json:"harness,omitempty" jsonschema_description:"The agent that runs it, such as claude or grok. Leave out for the one in Settings." jsonschema:"pattern=^[a-z0-9][a-z0-9-]{0,31}$"`
	Model        string       `json:"model,omitempty" jsonschema_description:"The model that agent runs on, by the name the agent knows it by. Only for a task that names its agent. Leave out for the agent's own choice."`
	Notify       []notifyDoc  `json:"notify,omitempty" jsonschema_description:"Where new rows to fix or check are posted besides the run page: slack."`
	Results      resultsDoc   `json:"results,omitempty" jsonschema_description:"Old way, still read: the words the report's Result column uses, and what each counts as: pass, fail, look, blocked or skip. Write them under of in a choice column of outputs instead; a saved task takes one or the other."`
	Outputs      outputsDoc   `json:"outputs,omitempty" jsonschema_description:"What a run publishes, each output under its name: a page, a file, a table or a record. The first is the main output and is published first. Leave out to let a run publish any page or file."`
	Check        *checkDoc    `json:"check,omitempty" jsonschema_description:"Which column sets the check a run reports on GitHub. Leave out for the check to follow the main output's own line."`
}

type outputDoc struct {
	Type    string               `json:"type" jsonschema_description:"page is an .html page or an .md report. file is any one file. table is rows of columns, published as a .json list or a .csv file. record is a table of one row." jsonschema:"enum=page,enum=file,enum=table,enum=record"`
	Columns map[string]columnDoc `json:"columns,omitempty" jsonschema_description:"The columns of a table or a record, in the order they are drawn. Only a table or a record has them." jsonschema:"minProperties=1"`
}

type columnDoc struct {
	Type         string     `json:"type" jsonschema_description:"text, number, date written as 2026-12-26, choice from the words under of, files as paths inside the same publish, or link as a full http or https address." jsonschema:"enum=text,enum=number,enum=date,enum=choice,enum=files,enum=link"`
	Required     bool       `json:"required,omitempty" jsonschema_description:"Every row must have a value here."`
	Unique       bool       `json:"unique,omitempty" jsonschema_description:"No two rows may hold the same value. Only a text, number, date or link column of a table."`
	RequiredWhen whenDoc    `json:"required_when,omitempty" jsonschema_description:"A row must have a value here when its choice column holds one word, written as {result: Pass}."`
	Of           resultsDoc `json:"of,omitempty" jsonschema_description:"The words of a choice column, and what each counts as: pass, fail, look, blocked or skip."`
}

// outputsDoc is the outputs map: each key an output's name, and at least one.
type outputsDoc map[string]outputDoc

func (outputsDoc) JSONSchema() *jsonschema.Schema {
	s := reflect(map[string]outputDoc{})
	s.Version = ""
	s.MinProperties = ptr(uint64(1))
	return s
}

// whenDoc is a required_when: one column and the word it must hold.
type whenDoc map[string]string

func (whenDoc) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{Type: "object", MinProperties: ptr(uint64(1)), MaxProperties: ptr(uint64(1)), AdditionalProperties: &jsonschema.Schema{Type: "string", MinLength: ptr(uint64(1))}}
}

type checkDoc struct {
	From string `json:"from" jsonschema_description:"The output and its choice column, written as cases.result. Each word counts as the outcome it stands for."`
}

type notifyDoc struct{}

func (notifyDoc) JSONSchema() *jsonschema.Schema {
	sinks := make([]any, len(domain.NotifySinks))
	for i, s := range domain.NotifySinks {
		sinks[i] = string(s)
	}
	return &jsonschema.Schema{Type: "string", Enum: sinks, Description: "A place a run's results are told."}
}

type resultsDoc struct{}

func (resultsDoc) JSONSchema() *jsonschema.Schema {
	outcomes := make([]any, len(domain.Outcomes))
	for i, o := range domain.Outcomes {
		outcomes[i] = string(o)
	}
	return &jsonschema.Schema{
		Type:                 "object",
		MinProperties:        ptr(uint64(1)),
		MaxProperties:        ptr(uint64(domain.MaxResultWords)),
		PropertyNames:        &jsonschema.Schema{MinLength: ptr(uint64(1)), MaxLength: ptr(uint64(domain.MaxResultWordChars))},
		AdditionalProperties: &jsonschema.Schema{Type: "string", Enum: outcomes},
	}
}

type permissions struct {
	Hosts       []repoHostDoc       `json:"hosts,omitempty" jsonschema_description:"Hosts its runs may reach with no key. A host alone may only be read."`
	Forge       forgeDoc            `json:"forge,omitempty" jsonschema_description:"GitHub access per repository: \".\" is the one the run started on. pull_request needs push. On another repository, comment, review and label only read it. alerts reads the repository's Dependabot alerts, and only where the GitHub App holds that permission."`
	PushDefault map[string][]string `json:"push_default,omitempty" jsonschema_description:"Old spelling of a push rule; still read. Per repository, the paths a run may push straight to the default branch, fast-forward only."`
	Tasks       []string            `json:"tasks,omitempty" jsonschema_description:"Saved tasks its runs may start, by name. A task started this way starts nothing."`
}

type forgeDoc struct{}

func (forgeDoc) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:                 "object",
		AdditionalProperties: forgeActions(),
	}
}

// forgeActions is the schema of the actions one repository's entry lists.
func forgeActions() *jsonschema.Schema {
	actions := []any{"read", "push", "pull_request", "comment", "review", "label", "alerts"}
	rule := withDesc(obj(props{
		{"push", withDesc(obj(props{
			{"branches", withDesc(&jsonschema.Schema{Type: "array", MinItems: ptr(uint64(1)), UniqueItems: true, Items: &jsonschema.Schema{Type: "string", MinLength: ptr(uint64(1))}}, "Branches a run may push to, fast-forward only.")},
			{"paths", withDesc(&jsonschema.Schema{Type: "array", MinItems: ptr(uint64(1)), Items: &jsonschema.Schema{Type: "string", MinLength: ptr(uint64(1))}}, "Paths a push may change, from the repository's root. Leave out for any.")},
		}, "branches"), "Push to those branches, and no others unless plain push is listed too.")},
	}, "push"), "A push rule.")
	return &jsonschema.Schema{Type: "array", UniqueItems: true, Items: &jsonschema.Schema{OneOf: []*jsonschema.Schema{{Type: "string", Enum: actions}, rule}}}
}

type concurrency struct {
	CancelInProgress bool `json:"cancel-in-progress,omitempty" jsonschema_description:"Stop the running task when a new one starts."`
}

type onDoc struct{}

func (onDoc) JSONSchema() *jsonschema.Schema {
	types := []any{string(domain.PROpened), string(domain.PRSynchronize), string(domain.PRReopened), string(domain.PRReadyForReview), string(domain.PRClosed)}
	maybe := func(desc string, s *jsonschema.Schema) *jsonschema.Schema {
		return &jsonschema.Schema{Description: desc, AnyOf: []*jsonschema.Schema{{Type: "null"}, s}}
	}
	list := func(s *jsonschema.Schema) *jsonschema.Schema {
		return &jsonschema.Schema{Type: "array", MinItems: ptr(uint64(1)), Items: s}
	}
	o := obj(props{
		{"pull_request", maybe("Start on pull request activity.", obj(props{
			{"types", withDesc(list(&jsonschema.Schema{Type: "string", Enum: types}), "Pull request activity to start on. Leave out for opened, synchronize and reopened.")},
			{"repositories", withDesc(list(&jsonschema.Schema{Type: "string"}), "Repositories this event covers, as owner/name. Leave out for every repository the saved task applies to.")},
		}))},
		{"schedule", withDesc(list(obj(props{
			{"cron", &jsonschema.Schema{Type: "string", Description: "Five fields: minute hour day-of-month month day-of-week."}},
			{"timezone", &jsonschema.Schema{Type: "string", Description: "An IANA zone name such as Europe/London. Leave out for UTC."}},
		}, "cron")), "Start on a timetable.")},
		{"workflow_dispatch", maybe("Start by hand, with optional inputs.", obj(props{
			{"inputs", &jsonschema.Schema{Type: "object", Description: "Inputs a person fills in when they start it; read as ${{ inputs.name }}.", AdditionalProperties: maybe("An input.", obj(props{
				{"description", &jsonschema.Schema{Type: "string", Description: "What the input is for."}},
				{"default", &jsonschema.Schema{Description: "The value when none is given."}},
				{"required", &jsonschema.Schema{Type: "boolean", Description: "Whether a value must be given."}},
				{"type", &jsonschema.Schema{Type: "string", Enum: []any{"string", "choice", "boolean", "number"}, Description: "The kind of value. Leave out for string."}},
				{"options", withDesc(list(&jsonschema.Schema{Type: "string"}), "The values a choice allows.")},
			}))}},
		}))},
	})
	o.Description = "What starts a run: pull requests, a schedule, or a person with Run."
	o.MinProperties = ptr(uint64(1))
	return o
}

type props []struct {
	name string
	s    *jsonschema.Schema
}

func obj(p props, required ...string) *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "object", Properties: jsonschema.NewProperties(), Required: required, AdditionalProperties: jsonschema.FalseSchema}
	for _, e := range p {
		s.Properties.Set(e.name, e.s)
	}
	return s
}

func withDesc(s *jsonschema.Schema, d string) *jsonschema.Schema { s.Description = d; return s }

func ptr[T any](v T) *T { return &v }
