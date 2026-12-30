# Sourced by whole-guard.sh and agent-test-guard.sh: who counts as an agent, what a WHOLE reason is, what a refusal says.
# CLAUDECODE is set by Claude Code, CODEX_SANDBOX by Codex on macOS and CODEX_SANDBOX_NETWORK_DISABLED by its sandboxed commands, CURSOR_AGENT by Cursor's agent shells. MOOR_AGENT is for any other harness.
moor_agent_vars="CLAUDECODE CODEX_SANDBOX CODEX_SANDBOX_NETWORK_DISABLED CURSOR_AGENT MOOR_AGENT"

moor_is_agent() {
	[ -z "${GITHUB_ACTIONS:-}" ] || return 1
	for moor_var in $moor_agent_vars; do
		eval "moor_val=\${$moor_var:-}"
		[ -z "$moor_val" ] || return 0
	done
	return 1
}

moor_whole_ok() {
	set -f
	# shellcheck disable=SC2086
	set -- $1
	set +f
	[ $# -ge 2 ]
}

moor_refuse() {
	printf 'refused: %s. GitHub runs the whole suites after you push.\n' "$1" >&2
	printf 'instead: %s. A deliberate full run needs WHOLE='"'"'reason in words'"'"' in front of the command.\n' "$2" >&2
}

moor_refuse_make() {
	what="make $1 would run the whole suite"
	instead="make test-changed tests what you changed"
	case "$1" in
	test-docker)
		what="make test-docker would run all the Docker tests"
		instead="make test-docker RUN='TestName' runs the Docker tests you name, and make test-changed lists the ones in your changed files"
		;;
	check | ci) what="make $1 would run the whole gate" ;;
	esac
	if [ -n "${2:-}" ]; then what="WHOLE='$2' is not a reason in words, so $what"; fi
	moor_refuse "$what" "$instead"
}
