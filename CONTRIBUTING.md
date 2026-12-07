# Contributing

## Before a pull request

```sh
make setup   # once, installs the pinned lint and audit tools
make check   # while you work: lint, audit and unit tests, no Docker or Postgres, run side by side
make ci      # before you push: the same gate as CI, its phases run side by side
```

`make ci` runs what it can find on your machine.

- With a Docker daemon it also runs `make test-store`, which starts a Postgres container, and `make test-docker`, which builds the images and starts real containers. Set `MOOR_SKIP_DOCKER_TESTS=1` to skip the second. CI does.
- Set `MOOR_TEST_POSTGRES_DSN` to use your own Postgres for the store tests instead of Docker.
- With `helm` installed it also lints and tests the chart.
- On a shared host, `make ci` runs 4 phases and 4 Docker tests at once. Set `CI_JOBS` and `MOOR_TEST_PARALLEL` to change either.
- `make test-docker RUN='TestA|TestB'` builds the images and runs only the named Docker tests, for the tests a change touches. Run the full `make ci` once before you push.
- `make test-docker SHARD=1/3` runs the first of three equal parts of the Docker tests. CI runs the three parts on three runners.
- A failed `make test-docker` keeps its full log in a temporary file and prints the path. A passing run deletes it.

## Generated files are committed

Templates in `internal/web` generate the `*_templ.go` files. Run `make generate` after you edit a `.templ` file and commit the result. `make ci` fails on a stale one.

`internal/web/static/app.css` is built from `internal/web/ui/app.css` and the templates, and git ignores it, so pull requests that change classes do not conflict on it. `make generate`, `make test`, `make lint` and the portal image build it when it is stale. Run `make generate` once on a fresh clone before a plain `go test` or `go run`: without it the portal serves no stylesheet and `TestAppCSSHoldsTheOldStylesheetInALayer` fails. The first build downloads the pinned Tailwind binary into `.tools/`, which git ignores.

The bundled editor, terminal, htmx and fonts under `internal/web/static` are committed too. `make assets` rebuilds them and needs Node and npm.

## Web styling

- Style with Tailwind utility classes and the tokens in `internal/web/ui/app.css`: colours, type sizes, spacing, radii and control heights. Do not write a hex colour, a `px` or `rem` length or an arbitrary value such as `p-[13px]` in a class. `TestTemplatesTakeEveryColourAndLengthFromTheTheme` fails on one. Add a token to `ui/app.css` when the design needs one.
- Do not add rules to `internal/web/static/style.css`. `app.css` imports it unchanged into a lower layer, so a utility wins over it. Pages move off it one at a time, and its rules go when the last user does.
- A legacy class that shares its name with a utility would be overridden by it. `ui/app.css` blocks `inline` for that reason until `run.templ` stops using it.
- Tests find elements by id, role or aria attribute, never by class, so a restyle does not break them.

## Commits

Use a conventional subject, `type(scope): subject`. Keep it at 72 characters or fewer and write it in the imperative. Leave out the body. Visible text uses the words in [TERMS.md](TERMS.md). `.house-rules.json` makes house-rules reject a commit that breaks this.

## Pull request body

house-rules also checks the body of a pull request.

- Use only these `##` headings, in this order. Empty ones can go, except `Why` and `Scope`.
  `Why`, `What changed`, `Scope`, `Tradeoffs`, `Blast Radius`, `Verification`, `Review tier`.
- `Why` takes one to three sentences. `What changed` takes one to three bullets.
- The body holds at most 200 words. Fenced code, images and `<details>` blocks do not count.
- A sentence has at most 25 words. Do not join clauses with `;` or a colon.
- Do not write a bare `path:line` or a backticked path. Link to a commit-pinned permalink.
