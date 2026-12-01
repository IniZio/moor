package settings

// InitialText is what the editor shows until the first save: the example document, with every secret not set.
const InitialText = `# Settings. Everyone in the organisation can read and edit this document.
# A secret shows only as set or not set. Type a new one in its place and save to replace it.
# No task may push to these branches, nor to a repository's default branch. * is text within one segment and
# ** is any segments. Leave the key out for this list, or write [] to protect the default branch alone.
protected_branches:
  - main
  - master
  - develop
  - release/**
  - production
  - staging
# Hosts a task reads with no rule of yours: package registries, system package repositories, container registries,
# toolchain downloads and certificate authorities, reached as a plain host list is, with no credential. A rule of
# yours for the same host comes first. Leave the key out for every group, write [] to turn them all off, or list the groups to keep.
# Groups: npm, pypi, rubygems, crates, go-modules, maven-central, gradle, google-maven, nuget, packagist, pub-dev, cocoapods, hex, debian, ubuntu, alpine, postgresql-apt, nodesource, docker-hub, ghcr, quay, gcr, registry-k8s, mcr, ecr-public, nodejs, python-builds, uv, mise, rust, go-dl, playwright, certificate-authorities.
# preset_hosts: [npm, pypi, debian]
credentials:
  github:
    # The product mints a token per task from the App's key, limited to the task's repository.
    github_app: {app_id: 12345, private_key: not set, webhook_secret: not set}
  anthropic:
    value: not set
  staging-api:
    value: not set
rules:
  npm:
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
  anthropic:
    # A model rule's box_env goes to the harness on the desk, not the Box. It holds a placeholder; the desk
    # proxy puts the key in its place. For a subscription token instead: inject {header: Authorization,
    # form: "Bearer {secret}"} and box_env {CLAUDE_CODE_OAUTH_TOKEN: placeholder}.
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: "*"
    box_env: {ANTHROPIC_API_KEY: placeholder}
  # grok:
  #   # For runner -harness grok: the session key of a Cursor sign-in to grok (~/.grok/auth.json key).
  #   hosts: [api2.cursor.sh]
  #   credential: grok
  #   inject: {header: Authorization, form: "Bearer {secret}"}
  #   allow: "*"
  #   box_env: {GROK_SESSION_TOKEN: placeholder}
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
    # GraphQL mutations a task may make. Merging is refused whatever this says.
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
    box_env: {GH_TOKEN: placeholder, GH_REPO: "{repo}"}
  github-git:
    hosts: [github.com]
    credential: github
    inject: {basic_user: x-access-token}
    # {allowed} is a submodule the task's repository declares on its default branch, or a skill source the home's
    # lock file pins. A task only fetches it.
    allow: ["GET|POST /{repo}.git/**", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack"]
  staging-api:
    hosts: [staging-api.shop.example]
    credential: staging-api
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**", "POST /orders"]
  staging-db:
    hosts: ["*.staging.shop.example:5432"]
    allow: "*"
`
