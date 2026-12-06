Words the portal uses. One word per thing.

| Term | Means | Never write |
| --- | --- | --- |
| task | One job an agent does on a repository, with its result page. | job, run, session |
| saved task | A stored prompt with its triggers and access. People start it again and again. | task spec, spec, task spec file |
| repository settings | The one document that adds hosts, keys and a setup command for tasks on a repository. | repository spec, repo spec, spec |
| Settings | The one document for the whole organisation. | org settings |
| agent | The program that runs the model, such as claude or grok. | harness, launcher |
| GitHub access | What a task may do on GitHub, such as read, push or open a pull request. | forge access, forge |
| Box | A fresh sandbox with the repository checked out. Define it once on each page that uses the word. | container, VM |
| result page | The page the agent publishes when it finishes. | report, output |
| machine | A computer that runs Boxes for the portal. | node, runner |
| Try | A saved task run against a candidate and a baseline, to compare them. | experiment, A/B run |
| ask | A question the agent puts to a person. | prompt, request |

YAML keys, API fields, routes, CLI flags and Go names keep their old words. This page covers only what a person reads.
