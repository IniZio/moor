package domain

// DenyReason is the x-deny-reason a proxy answers a refused request with.
type DenyReason string

const (
	DenyHost DenyReason = "host_not_allowed"
	// DenyRequest is a host a rule covers, with a method and path none of its entries allows.
	DenyRequest DenyReason = "request_not_allowed"
	// DenyAsk is a request an ask entry holds until a person allows it.
	DenyAsk DenyReason = "needs_approval"
	// DenyGraphQL is a GraphQL request the judge refused: not one operation, a query past the task's repositories,
	// or a mutation off the rule's list. Off GitHub's API it is also any request but a POST of JSON to /graphql under a rule
	// that lists its mutations.
	DenyGraphQL DenyReason = "graphql_not_allowed"
	// DenyMerge is a request that would merge a pull request, which no rule can allow.
	DenyMerge DenyReason = "merge_not_allowed"
	// DenyPush is a push to the default branch that no push_default grant of the task spec allows, a branch delete or a
	// tag push, which no rule can allow.
	DenyPush DenyReason = "push_not_allowed"
	// DenyProtected is a push to a branch that the settings' protected_branches name, which no rule can allow.
	DenyProtected DenyReason = "branch_protected"
	// DenyShadow is a forge write of a task a Try measures. Such a task only reads the forge.
	DenyShadow     DenyReason = "shadow_unsimulated"
	DenyShadowSlow DenyReason = "shadow_push_timeout"
	// DenyForge is a call to a repository the task's forge actions do not grant: a fetch off its read set, or a call
	// the forge asked a credential for.
	DenyForge DenyReason = "forge_not_granted"
	// DenyPullOwn is an edit, close or reopen of a pull request that no moor task opened, which no rule can allow.
	DenyPullOwn DenyReason = "pull_not_own"
)

var denyReasons = []DenyReason{DenyHost, DenyRequest, DenyAsk, DenyGraphQL, DenyMerge, DenyPush, DenyProtected, DenyShadow, DenyShadowSlow, DenyForge, DenyPullOwn}
