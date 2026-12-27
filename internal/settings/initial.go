package settings

// InitialText is what the editor shows until the first save: the example document. It holds no secret.
const InitialText = `# Branches no task may push to.
protected_branches:
  - main
  - master
  - develop
  - release/**
  - production
  - staging
# Package registries and toolchain hosts tasks may read. Leave out for all.
# preset_hosts: [npm, pypi, debian]
# Days a saved agent session is kept after its last save, whatever the task's state: 1 to 365. Leave out for 30.
# session_days: 30
# Who tasks act as on GitHub.
credentials:
  github:
    github_app: {app_id: 12345}
# Hosts tasks may reach, and the key each one uses; a task edits or closes only pull requests moor opened.
rules:
  npm:
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: "*"
    box_env: {ANTHROPIC_API_KEY: placeholder}
  github-api:
    hosts: [api.github.com]
    credential: github
    inject: {header: Authorization, form: "token {secret}"}
    allow:
      - "GET /repos/{repo}/**"
      - "GET|POST /repos/{repo}/pulls"
      - "POST /graphql"
    ask:
      - "DELETE /repos/{repo}/**"
    graphql_mutations:
      - createPullRequest
      - updatePullRequest
      - markPullRequestReadyForReview
      - convertPullRequestToDraft
      - addComment
      - updateIssueComment
      - addPullRequestReview
      - submitPullRequestReview
      - requestReviews
      - addLabelsToLabelable
      - removeLabelsFromLabelable
      - closePullRequest
    box_env: {GH_TOKEN: placeholder, GH_REPO: "{repo}"}
  github-git:
    hosts: [github.com]
    credential: github
    inject: {basic_user: x-access-token}
    allow: ["GET|POST /{repo}.git/**", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack"]
`
