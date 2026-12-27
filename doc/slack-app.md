# The Slack app

moor talks to Slack as one Slack app, with two secrets in the organisation's settings. The secret `slack` holds the bot token, which starts with `xoxb-`. The secret `slack-app` holds the app-level token, which starts with `xapp-` and opens the Socket Mode link that carries mentions to moor.

A Web API call that the Slack app's scopes do not allow fails with `missing_scope`. Slack names the missing scope in its answer. moor says which scope is missing. moor also says to reinstall the Slack app with it.

Each fault shows where a person already looks. A mention moor cannot read, or cannot put the eyes on, shows under the `slack-app` row of Settings. A reply moor cannot post shows on the task. A missing app-level scope shows as the reason Slack is not connected.

## Which repository a mention starts on

A repository's settings name its channel in the `slack` key, by id or by `#name`.

```yaml
slack: "#dev"
```

A mention starts a task on the one repository its channel names. When two repositories name the channel, moor asks which in the thread. Write the key as a mapping to make one of them the default. A new thread in the channel then starts on it with no question.

```yaml
slack: {channel: "#dev", default: true}
```

A line that begins with another repository's name still starts on that one, such as `@moor shop-api fix the login copy`. When two repositories of one channel are both marked, neither wins and moor asks as before. The first status line of the thread names the repository.

An agent sets the mark with a proposal on the repository's settings, which a person applies.

## Bot scopes

Add these under OAuth & Permissions, then reinstall the Slack app.

| Scope | Why moor needs it | Slack's page |
| --- | --- | --- |
| `app_mentions:read` | Slack sends the `app_mention` event only to an app with it. | [app_mentions.read](https://docs.slack.dev/reference/scopes/app_mentions.read) |
| `chat:write` | `chat.postMessage`, `chat.update` and `chat.postEphemeral`: replies, status cards and notes to one person. | [chat.postMessage](https://docs.slack.dev/reference/methods/chat.postMessage), [chat.update](https://docs.slack.dev/reference/methods/chat.update), [chat.postEphemeral](https://docs.slack.dev/reference/methods/chat.postEphemeral) |
| `reactions:write` | `reactions.add`: the eyes on a mention. | [reactions.add](https://docs.slack.dev/reference/methods/reactions.add) |
| `users:read` | `users.info`: who wrote the mention. | [users.info](https://docs.slack.dev/reference/methods/users.info) |
| `users:read.email` | The email field of `users.info`, which matches a person to their moor sign-in. | [users.read.email](https://docs.slack.dev/reference/scopes/users.read.email) |
| `channels:read` | `conversations.info` of a public channel: its name and whether it is shared. | [conversations.info](https://docs.slack.dev/reference/methods/conversations.info) |
| `groups:read` | `conversations.info` of a private channel the Slack app is in. | [groups.read](https://docs.slack.dev/reference/scopes/groups.read) |

`auth.test` asks no scope. `im:read` and `mpim:read` cover `conversations.info` of a direct message and a group direct message, which moor does not read. The history scopes (`channels:history`, `groups:history`) are not needed, as moor reads mentions only.

## App-level scope

| Scope | Why moor needs it | Slack's page |
| --- | --- | --- |
| `connections:write` | `apps.connections.open` opens the Socket Mode link. It takes the app-level token and no bot token. | [apps.connections.open](https://docs.slack.dev/reference/methods/apps.connections.open) |

Under Event Subscriptions, subscribe the bot to `app_mention`. Turn on Socket Mode and Interactivity.

## In the tests

The fake Slack in [slacktest](../internal/adapter/slack/slacktest) holds each call to a table with one row per method, in [table.go](../internal/adapter/slack/slacktest/table.go). It answers a missing scope as Slack does. The body is `{"ok":false,"error":"missing_scope","needed":"...","provided":"..."}`. The token's scopes come back in the `X-OAuth-Scopes` header.

`slacktest.WithScopes` and `slacktest.WithAppScopes` create the fake's app with another scope set. A call to a method the table has no row for fails the test.
