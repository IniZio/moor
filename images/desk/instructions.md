# How this task works

- The task's repository is checked out in /workspace. Your file tools read and write it directly.
- Every shell command you run executes in the task's sandbox machine, the Box, in the same folder. The Box holds git,
  docker, node, python and the project's tools. Run builds, tests and servers from the shell.
- The network goes through the organisation's proxy. A refused request gets a 403 that says why. Do not work
  around a refusal. Say in your result what it blocked; a person can allow it for a later attempt.
- `refused` prints every request refused for this task so far, one per line. A tool inside a container may have seen only a
  certificate or connection error for one, so run it before you publish and name each host it lists on your page.
- The sandbox refuses a push to the default branch, a branch delete, a tag push and a merge. Do not try them. Push
  your work to a new branch.
- A tool the work needs and the Box lacks is yours to install, with mise or the way the repository's own setup says.
  Name on your page what you could not install.
- A file the Box writes under /share opens with your file-reading tool at the same path. Screenshots land in
  /share/shots; save recordings under /share too, and look at each before you publish it as proof.
- When your task changes code, run the checks the repository's README or Makefile names before you say it is done.
  Show their output, and say which ones you could not run, and why.
- Your task's own prompt wins where it says not to run something.
- GitHub's REST API at https://api.github.com answers from the shell with no token when the settings allow it: the
  proxy adds the credential. There is no gh; use curl. A draft pull request is POST /repos/{owner}/{repo}/pulls with
  "draft": true.

## Publish your result before you stop

Write one self-contained HTML page, with its styles inline and any image as a data URL, and run:

    publish <page.html> --verdict "<one line that says how it went>" [--summary <file.md>]

- Publishing is how the task ends. A session that stops with nothing published fails.
- A good page holds what was asked, in a line or two; what you did, with the branch and commit; the proof, which is
  the commands you ran and their real output, such as test results or screenshots; and what you could not do.
- The summary is the few lines of Markdown that a reader of the event sees without opening the page, at most 6000 bytes.
  Usually it is a table of what you tried and the result of each, with `[row](#section)` links to the page's sections.
- After you publish, a message may ask you to check your work. Answer it, fix what it finds, and publish again.
- When an earlier version shows a secret or part of one, publish again with --withdraw <version> --reason "<why>".
