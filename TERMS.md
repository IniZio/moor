Words the portal uses. One word per thing.

| Term | Means | Never write |
| --- | --- | --- |
| task | One job an agent does on a repository, with its result page. | |
| saved task | A stored prompt with its triggers and access. People start it again and again. | task spec, spec, task spec file |
| stored prompt | The prompt a task started with, kept with its access, when no saved task started it. | |
| repository settings | The one document that adds hosts, keys and a setup command for tasks on a repository. | repository spec, repo spec, spec |
| Settings | The one document for the whole organisation. | org settings |
| agent | The program that runs the model, such as claude or grok. | harness, launcher |
| GitHub access | What a task may do on GitHub, such as read, push or open a pull request. | forge access, forge |
| Box | A fresh sandbox with the repository checked out. Define it once on each page that uses the word. | |
| result page | The page the agent publishes when it finishes. | |
| host | A computer that joined moor and runs Boxes for the portal. | machine |
| Prepare task | A task that runs a repository's setup command in a Box and saves what it made for later tasks. | |
| Try | A saved task run against a candidate and a baseline, to compare them. | |
| ask | A question the agent puts to a person. | |
| Inbox | What waits on you: questions, proposed changes, blocked requests and your own tasks when they end. | |
| watch | To also get every question, proposal, blocked request and end of a repository or a saved task in your Inbox. | notify level, notification level |
| connection | A service tasks sign in to, such as GitHub or Anthropic, with its keys. | credential, credentialed, secret |

YAML keys, API fields, routes, CLI flags and Go names keep their old words. This page covers what a person reads on a page and what an agent reads from moor (tool texts, answers and refusals).
