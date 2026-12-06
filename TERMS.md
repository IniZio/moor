Words the portal uses. One word per thing.

| Term | Means | Never write |
| --- | --- | --- |
| task | One job an agent does on a repository, with its result page. | |
| saved task | A stored prompt with its triggers and access. People start it again and again. | task spec, spec, task spec file |
| repository settings | The one document that adds hosts, keys and a setup command for tasks on a repository. | repository spec, repo spec, spec |
| Settings | The one document for the whole organisation. | org settings |
| agent | The program that runs the model, such as claude or grok. | harness, launcher |
| GitHub access | What a task may do on GitHub, such as read, push or open a pull request. | forge access, forge |
| code host | Where the repositories live. GitHub today. Core error text says code host, the portal's own labels say GitHub. | forge |
| Box | A fresh sandbox with the repository checked out. Define it once on each page that uses the word. | |
| result page | The page the agent publishes when it finishes. | |
| machine | A computer that runs Boxes for the portal. | |
| Try | A saved task run against a candidate and a baseline, to compare them. | |
| ask | A question the agent puts to a person. | |

YAML keys, API fields, routes, CLI flags and Go names keep their old words. This page covers only what a person reads.
