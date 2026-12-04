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
	Harness           string                `json:"harness,omitempty" jsonschema_description:"The launcher a task runs, such as claude or grok: 1-32 of a-z, 0-9 and -. Leave it out for claude." jsonschema:"pattern=^[a-z0-9][a-z0-9-]{0,31}$"`
	Experiments       map[string]experiment `json:"experiments,omitempty" jsonschema_description:"A/B tests. Each new task that leaves the field to these settings runs one arm, picked by weight from its id; its lock records the arm under the test's name. Remove the entry to end the test; tasks already started keep their arm."`
	HeldOut           heldOutDoc            `json:"held_out,omitempty" jsonschema_description:"The cases a home change is tried on after it merges: the new home against the one before, in the background. A loss opens a pull request on the home that reverts the change. Merging never waits for it."`
	ProtectedBranches []string              `json:"protected_branches,omitempty" jsonschema_description:"Branch patterns no task may push to, besides a repository's default branch. * is text within one segment, ** is any segments. Leave the key out for the built-in list, or write [] to protect the default branch alone."`
	PresetHosts       []presetHost          `json:"preset_hosts,omitempty" jsonschema_description:"Host groups a task reads with no rule of yours: package registries, system package repositories, toolchain downloads. Leave the key out for every group, write [] for none."`
	Credentials       map[string]credential `json:"credentials,omitempty" jsonschema_description:"Named secrets. A secret shows as set or not set; type a new one in its place and save to replace it."`
	Rules             map[string]ruleDoc    `json:"rules,omitempty" jsonschema_description:"Named rules for hosts a task may reach: what is allowed, what asks first, and which credential is injected."`
}

type experiment struct {
	Field string         `json:"field" jsonschema_description:"The lock field the test sets. harness is the one there is so far." jsonschema:"enum=harness"`
	Arms  map[string]int `json:"arms" jsonschema_description:"Each value the field takes, such as a launcher name, and its weight of 1 to 100. Two arms or more." jsonschema:"minProperties=2"`
}

type heldOutDoc struct {
	Recent int           `json:"recent,omitempty" jsonschema_description:"How many of each spec's newest real runs, on repositories other than the one the change came from, join the cases. Leave it out for none." jsonschema:"minimum=0,maximum=20"`
	Cases  []heldOutCase `json:"cases,omitempty" jsonschema_description:"Fixed cases, such as a fixture repository: each a spec and the input a Run of it takes."`
}

type heldOutCase struct {
	Spec  string `json:"spec" jsonschema_description:"The name of a task spec."`
	Input string `json:"input" jsonschema_description:"What a Run of the spec takes: a repository, or a pull request link for a pull request spec."`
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

type secret string

func (secret) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", MinLength: ptr(uint64(1)), Description: "set keeps the stored secret, not set means none, anything else is a new secret that is stored and then shows as set."}
}

// credential is a value or a GitHub App, one of them.
type credential struct{}

func (credential) JSONSchema() *jsonschema.Schema {
	one := func(title, desc string, props *jsonschema.Schema) *jsonschema.Schema {
		props.Title, props.Description = title, desc
		return props
	}
	return &jsonschema.Schema{
		Type:        "object",
		Description: "A secret: value, or github_app, one of them.",
		OneOf: []*jsonschema.Schema{
			one("value", "A single secret.", obj(props{{"value", secret("").JSONSchema()}}, "value")),
			one("github_app", "A GitHub App the product mints a token from per task, limited to the task's repository.", obj(props{{"github_app", githubApp()}}, "github_app")),
		},
	}
}

func githubApp() *jsonschema.Schema {
	return withDesc(obj(props{
		{"app_id", &jsonschema.Schema{Type: "integer", Minimum: "1", Description: "The number of the GitHub App."}},
		{"private_key", withDesc(secret("").JSONSchema(), "The App's private key.")},
		{"webhook_secret", withDesc(secret("").JSONSchema(), "The secret GitHub signs the App's webhooks with.")},
		{"api_url", &jsonschema.Schema{Type: "string", Description: "The API address of a GitHub Enterprise server. Leave out for github.com."}},
	}, "app_id", "private_key"), "GitHub App settings.")
}

type ruleDoc struct {
	Hosts            []string          `json:"hosts" jsonschema_description:"Hosts the rule covers, as host or host:port. A leading *. matches subdomains."`
	Credential       string            `json:"credential,omitempty" jsonschema_description:"A name under credentials. Goes with inject."`
	Inject           inject            `json:"inject,omitempty" jsonschema_description:"How the credential is put into a request. Goes with credential."`
	Allow            access            `json:"allow" jsonschema_description:"* for any request, or entries such as \"GET /**\" or \"GET|POST /repos/{repo}/pulls\"."`
	Ask              []string          `json:"ask,omitempty" jsonschema_description:"Entries that wait for a person's yes before they go through."`
	BoxEnv           map[string]string `json:"box_env,omitempty" jsonschema_description:"Environment variables set in the task. A value of placeholder stands for the rule's credential."`
	GraphQLMutations []string          `json:"graphql_mutations,omitempty" jsonschema_description:"GraphQL mutations a task may make. Merging is refused whatever this says."`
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
	Hosts    []repoHostDoc         `json:"hosts,omitempty" jsonschema_description:"Box egress this repository's tasks may reach with no credential. A host alone allows GET and HEAD; host: [entries] names methods and paths, such as \"GET /releases/**\". On a host an org rule lists paths for with no credential, the entries add to that rule's; a host an org rule adds a credential to is refused."`
	EtcHosts map[string]string     `json:"etc_hosts,omitempty" jsonschema_description:"Names written to the Box's /etc/hosts. The address is an IP address, or box for the Box's own address."`
	Setup    string                `json:"setup,omitempty" jsonschema_description:"The setup command, on one line. There is no default: leave it out until a working recipe is known. It runs once per work tree when the Box starts." jsonschema:"pattern=^[^\\r\\n]*$"`
	Secrets  map[string]repoSecret `json:"secrets,omitempty" jsonschema_description:"A credentialed host for this repository alone. The value is set on its chip and stored apart from this text."`
	Read     []string              `json:"read,omitempty" jsonschema_description:"Extra repositories added to the read set, as host/owner/name, fetched read only. The forge app must be installed on each." jsonschema:"pattern=^[^/ ]+\\.[^/ ]+/[^/ ]+/[^/ ]+$"`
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
	Hosts  []string          `json:"hosts" jsonschema_description:"Hosts the secret is sent to, as host or host:port. A leading *. matches subdomains."`
	Secret string            `json:"secret" jsonschema_description:"stored: the value is set on its chip. forge and mcp are for the org settings." jsonschema:"enum=stored"`
	Send   inject            `json:"send" jsonschema_description:"How the secret is put into a request."`
	Allow  access            `json:"allow" jsonschema_description:"* for any request, or entries such as \"GET /**\"."`
	Ask    []string          `json:"ask,omitempty" jsonschema_description:"Entries that wait for a person's yes before they go through."`
	Env    map[string]string `json:"env,omitempty" jsonschema_description:"Environment variables set in the task. A value of secret stands for the secret's placeholder."`
}

type specDoc struct {
	Name         string       `json:"name" jsonschema_description:"The spec's name, as people call it."`
	Repositories []string     `json:"repositories,omitempty" jsonschema_description:"Repositories the spec applies to, as owner/name. Leave out for every allowed repository."`
	On           onDoc        `json:"on" jsonschema_description:"What starts a task: at least one event."`
	Concurrency  concurrency  `json:"concurrency,omitempty" jsonschema_description:"What happens when a task starts while another of this spec runs."`
	Permissions  *permissions `json:"permissions,omitempty" jsonschema_description:"What the spec's tasks may do. Leave out for nothing: no forge token."`
	Prompt       string       `json:"prompt" jsonschema_description:"What the agent is asked to do. ${{ ... }} expressions are filled in per run."`
	Review       string       `json:"review,omitempty" jsonschema_description:"What the agent is asked to check once the task is done."`
	Harness      string       `json:"harness,omitempty" jsonschema_description:"The launcher a task runs, such as claude or grok: 1-32 of a-z, 0-9 and -. Leave it out for the one Settings names." jsonschema:"pattern=^[a-z0-9][a-z0-9-]{0,31}$"`
}

type permissions struct {
	Forge []string `json:"forge,omitempty" jsonschema_description:"Actions on the task's own repository. Each asks its token areas; pull_request needs push." jsonschema:"enum=read,enum=push,enum=pull_request,enum=comment,enum=review,enum=label,uniqueItems=true"`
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
			{"repositories", withDesc(list(&jsonschema.Schema{Type: "string"}), "Repositories this event covers, as owner/name. Leave out for every repository the spec applies to.")},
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
			}))}},
		}))},
	})
	o.Description = "What starts a task: at least one event."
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
