# Agents

The whole test suites run on GitHub after you push, and the lead watches them. Your own run stays small.

## The loop

1. Edit.
2. `make test-changed` tests and lints what your worktree changed since origin/develop, committed or not. Its last line says what it ran and what it left for GitHub.
3. A change that needs a Docker test names it: `make test-changed RUN='TestA|TestB'`. Without RUN it prints the Docker tests in your changed files as a command to copy.
4. Push. GitHub runs the rest.

## Refused commands

For an agent, `make test`, `make check`, `make ci`, `make ci-unit`, `make ci-store`, `make test-store`, `make test-no-portal` and `make test-docker` refuse at once, with the narrow command to run instead. `go test ./...` and `go test -race -count=1` over many packages count the same way.

A narrowing variable lets the narrow form run: `RUN` or `SHARD` for test-docker, `UNIT_PART` for ci-unit and test-no-portal, `STORE_SHARD` for ci-store and test-store.

A deliberate full run takes a reason in words, which it prints: `WHOLE='why a full run is needed' make ci`. An empty or one-word reason is refused.
