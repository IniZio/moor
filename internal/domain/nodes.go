package domain

// ReadPullByNumber is the query that reads one pull request of a repository the task may read, without its node id.
const ReadPullByNumber = "repository(owner:, name:) { pullRequest(number:) }"

// ShadowPullPrefix starts the node id of a pull request a Try's shadow opened.
const ShadowPullPrefix = "SHADOW_PR_"

// The refusals of a GraphQL node, each with what to do instead: the id is no pull request of the task's repositories,
// the id is not written out in the query, or GitHub did not say what the id is.
const (
	NodeOffRepos   = "query node reads only a pull request of the task's repositories, so read this one with " + ReadPullByNumber
	NodeUnreadable = "query node names its id by a value the judge cannot read, so write the id in the query or read the pull request with " + ReadPullByNumber
	NodeUnasked    = "query node was refused because GitHub did not say what its id is, so retry it or read the pull request with " + ReadPullByNumber
)

// nodeAdvice is what a blocked row of a refused node says.
var nodeAdvice = map[string]string{
	NodeOffRepos:   "A task reads a node only when it is a pull request of its repositories, so read this one with " + ReadPullByNumber,
	NodeUnreadable: "A node's id must be written in the query, so write it or read the pull request with " + ReadPullByNumber,
	NodeUnasked:    "GitHub did not say what the node is, so retry or read the pull request with " + ReadPullByNumber,
}
