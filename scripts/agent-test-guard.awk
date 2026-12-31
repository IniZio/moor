# Reads one shell command line from MOOR_GUARD_INPUT, or the JSON of a Claude Code PreToolUse hook that holds it in tool_input.command. Prints "kind<TAB>argument<TAB>weak WHOLE" for the first whole-suite run it finds and nothing otherwise.
function decode(s,    k, i, c, nx, out, v, j) {
	k = index(s, "\"tool_input\"")
	if (k) s = substr(s, k)
	k = index(s, "\"command\"")
	if (!k) return ""
	s = substr(s, k + 9)
	if (!match(s, /^[ \t\r\n]*:[ \t\r\n]*"/)) return ""
	s = substr(s, RLENGTH + 1)
	out = ""
	for (i = 1; i <= length(s); i++) {
		c = substr(s, i, 1)
		if (c == "\"") break
		if (c != "\\") { out = out c; continue }
		nx = substr(s, i + 1, 1)
		i++
		if (nx == "n") out = out "\n"
		else if (nx == "t") out = out "\t"
		else if (nx == "r") out = out "\r"
		else if (nx == "u") {
			v = 0
			for (j = 1; j <= 4; j++) v = v * 16 + index("0123456789abcdef", tolower(substr(s, i + j, 1))) - 1
			out = out (v > 0 && v < 128 ? sprintf("%c", v) : "?")
			i += 4
		} else out = out nx
	}
	return out
}

function push(t) { n++; tk[n] = t }
function flush() { if (has) push(cur); cur = ""; has = 0 }
function sep() { flush(); push(SEP) }

function tokenize(s,    i, c, nx, inq, len) {
	n = 0; cur = ""; has = 0; inq = ""
	len = length(s)
	for (i = 1; i <= len; i++) {
		c = substr(s, i, 1); nx = substr(s, i + 1, 1)
		if (inq == "'") { if (c == "'") inq = ""; else cur = cur c; continue }
		if (inq == "\"") {
			if (c == "\\" && (nx == "\"" || nx == "\\" || nx == "$" || nx == "`")) { cur = cur nx; i++ }
			else if (c == "\"") inq = ""
			else cur = cur c
			continue
		}
		if (c == "\\") { if (nx != "\n") { cur = cur nx; has = 1 }; i++; continue }
		if (c == "'" || c == "\"") { inq = c; has = 1; continue }
		if (c == " " || c == "\t" || c == "\r") { flush(); continue }
		if (c == "\n" || c == ";" || c == "(" || c == ")" || c == "`") { sep(); continue }
		if (c == "&" || c == "|") { if (nx == c) i++; sep(); continue }
		if (c == "#" && cur == "" && !has) { while (i < len && substr(s, i + 1, 1) != "\n") i++; continue }
		cur = cur c; has = 1
	}
	flush()
}

function words(v,    k, j, w, c) {
	k = split(v, w, /[ \t]+/)
	c = 0
	for (j = 1; j <= k; j++) if (w[j] != "") c++
	return c
}
function whole_value() { return ("WHOLE" in ev) ? ev["WHOLE"] : "" }
function reason_ok(    v) { v = whole_value(); return words(v) >= 2 }
function weak(    v) { v = whole_value(); return v != "" && !reason_ok() ? v : "" }
function refuse(kind, arg) { verdict = kind "\t" arg "\t" weak() }
function assigned(t) { return t ~ /^[A-Za-z_][A-Za-z0-9_]*=/ }
function record(t,    k) { k = index(t, "="); ev[substr(t, 1, k - 1)] = substr(t, k + 1) }
function filled(name) { return (name in ev) && ev[name] ~ /[^ \t]/ }

function do_make(i,    t, nt, tg, j, ok) {
	nt = 0
	for (; i <= m; i++) {
		t = sg[i]
		if (t ~ /^-/) {
			if (t == "-C" || t == "-f" || t == "-I" || t == "-o" || t == "-W" || t == "--directory" || t == "--file") i++
			else if (t == "-j" && sg[i + 1] ~ /^[0-9]+$/) i++
			continue
		}
		if (assigned(t)) { record(t); continue }
		tg[++nt] = t
	}
	for (j = 1; j <= nt; j++) {
		t = tg[j]
		if (t == "test" || t == "check" || t == "ci") ok = 0
		else if (t == "test-no-portal" || t == "ci-unit") ok = filled("UNIT_PART")
		else if (t == "test-store" || t == "ci-store") ok = filled("STORE_SHARD")
		else if (t == "test-docker") ok = filled("RUN") || filled("SHARD")
		else if (t == "test-map") ok = filled("MAP_PKGS")
		else continue
		if (ok || reason_ok()) continue
		refuse("make", t)
		return
	}
}

function do_go(i,    j, t, f, val, hasv, np, pk, whole, weight, docker, p, tags, count, race, run) {
	if (sg[i] == "-C") i += 2
	if (sg[i] != "test") return
	np = 0
	for (j = i + 1; j <= m; j++) {
		t = sg[j]
		if (t == "--" || t == "-args") break
		if (t ~ /^-/) {
			f = t; sub(/^--?/, "", f); val = ""; hasv = 0
			if (index(f, "=")) { val = substr(f, index(f, "=") + 1); f = substr(f, 1, index(f, "=") - 1); hasv = 1 }
			else if (f in valued) { val = sg[j + 1]; j++; hasv = 1 }
			if ((f == "run" || f == "list") && hasv && val != "") run = 1
			else if (f == "tags") tags = tags "," val
			else if (f == "count") count = val
			else if (f == "race") race = (!hasv || val != "false")
			continue
		}
		pk[++np] = t
	}
	if (run) return
	gsub(/ /, ",", tags)
	for (j = 1; j <= np; j++) {
		p = pk[j]; sub(/\/$/, "", p)
		if (p == "./..." || p == "..." || p == "all") whole = 1
		else if (p ~ /^\.\/[^\/]+\/\.\.\.$/) weight += 4
		else weight++
		if (p ~ /^(\.\/)?(e2e|cmd\/runner|internal\/adapter\/docker)(\/|$)/) docker = 1
	}
	if (reason_ok()) return
	if (whole) refuse("go-whole", "")
	else if (weight > 3 && (count == "1" || race)) refuse("go-many", weight)
	else if (docker && ("," tags ",") ~ /,(docker|realrun),/) refuse("go-docker", "")
}

function segment(a, b,    j, t, i, base, k, name) {
	m = 0
	for (j = a; j <= b; j++) {
		t = tk[j]
		if (t ~ /^[0-9]*(>>|>|<)$/) { j++; continue }
		if (t ~ /^[0-9]*(>>|>|<)./) continue
		if (m == 0 && (t == "{" || t == "}" || t == "!" || t == "if" || t == "then" || t == "else" || t == "do" || t == "while" || t == "until")) continue
		sg[++m] = t
	}
	split("", ev)
	i = 1
	while (i <= m && verdict == "") {
		t = sg[i]
		if (assigned(t)) { record(t); i++; continue }
		base = t; sub(/.*\//, "", base)
		if (base == "env") {
			i++
			while (i <= m) {
				if (sg[i] == "-u" || sg[i] == "-C" || sg[i] == "-S") i += 2
				else if (sg[i] ~ /^-/) i++
				else if (assigned(sg[i])) { record(sg[i]); i++ }
				else break
			}
			continue
		}
		if (base == "nice") { i++; if (sg[i] == "-n") i += 2; else if (sg[i] ~ /^-[0-9]+$/) i++; continue }
		if (base == "timeout") {
			i++
			while (i <= m && sg[i] ~ /^-/) i += (sg[i] == "-s" || sg[i] == "-k") ? 2 : 1
			i++
			continue
		}
		if (base == "time" || base == "command" || base == "exec" || base == "nohup" || base == "setsid" || base == "host-slot.sh") { i++; continue }
		if (base == "sudo") { i++; while (i <= m && sg[i] ~ /^-/) i++; continue }
		if (base == "sh" || base == "bash" || base == "dash" || base == "zsh") {
			k = i + 1
			if (sg[k] ~ /^-[a-z]*c$/) { queue[++qt] = sg[k + 1]; return }
			name = sg[k]; sub(/.*\//, "", name)
			if (name == "host-slot.sh") { i = k + 1; if (sg[i] == "--held") i++; continue }
			return
		}
		if (base == "make" || base == "gmake") { do_make(i + 1); return }
		if (base == "go") { do_go(i + 1); return }
		return
	}
}

BEGIN {
	SEP = "\001"
	split("run tags count timeout parallel p cpu bench benchtime coverprofile covermode coverpkg exec o vet skip shuffle mod C ldflags gcflags asmflags outputdir trace cpuprofile memprofile blockprofile mutexprofile fuzz fuzztime fuzzminimizetime list overlay pgo toolexec modfile pkgdir compiler buildmode", vf, " ")
	for (k in vf) valued[vf[k]] = 1
	input = ENVIRON["MOOR_GUARD_INPUT"]
	if (input ~ /^[ \t\r\n]*\{/ && index(input, "\"command\"")) input = decode(input)
	qh = 0; qt = 1; queue[1] = input
	while (qh < qt && verdict == "") {
		qh++
		tokenize(queue[qh])
		s = 1
		for (i = 1; i <= n + 1 && verdict == ""; i++) {
			if (i == n + 1 || tk[i] == SEP) { if (i > s) segment(s, i - 1); s = i + 1 }
		}
	}
	if (verdict != "") print verdict
	exit 0
}
