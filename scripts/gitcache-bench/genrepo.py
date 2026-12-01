import os, random, sys
mode, args = sys.argv[1], [int(a) for a in sys.argv[2:]]
if mode == "new":
    commits, per, nbranch, ntag, seed, *shape = args
elif mode == "pr":
    back, changed, added, seed, *shape = args
else:
    commits, per, seed, *shape = args
dirs, per_dir, lo, hi = shape or [40, 100, 10_000, 50_000]
rnd = random.Random(seed)
out = sys.stdout.buffer
paths = [f"d{d:02d}/f{f:03d}.bin" for d in range(dirs) for f in range(per_dir)]
mark = 0
t0 = 1700000000 + (seed % 1000) * 86400


def blob():
    global mark
    mark += 1
    data = os.urandom(rnd.randint(lo, hi))
    out.write(b"blob\nmark :%d\ndata %d\n" % (mark, len(data)) + data + b"\n")
    return mark


def commit(ref, parent, changes, n, msg):
    global mark
    mark += 1
    m = msg.encode()
    out.write(b"commit %s\nmark :%d\ncommitter gen <gen@example.org> %d +0000\ndata %d\n%s\n" % (ref.encode(), mark, t0 + n * 60, len(m), m))
    if parent:
        out.write(b"from %s\n" % parent)
    for p, b in changes:
        out.write(b"M 100644 :%d %s\n" % (b, p.encode()))
    return b":%d" % mark


if mode == "pr":
    news = [(f"pr/n{i:04d}.bin", blob()) for i in range(added)]
    commit("refs/pull/1/head", b"refs/heads/main~%d" % back, [(p, blob()) for p in rnd.sample(paths, changed)] + news, 0, f"pr {seed}")
    out.write(b"done\n")
    sys.exit(0)

if mode == "more":
    tip = b"refs/heads/main^0"
    for i in range(commits):
        tip = commit("refs/heads/main", tip, [(p, blob()) for p in rnd.sample(paths, per)], i, f"more {seed} {i}")
    out.write(b"done\n")
    sys.exit(0)

main = [commit("refs/heads/main", None, [(p, blob()) for p in paths], 0, "initial")]
for i in range(1, commits):
    main.append(commit("refs/heads/main", main[-1], [(p, blob()) for p in rnd.sample(paths, per)], i, f"main {i}"))
for b in range(nbranch):
    tip = main[rnd.randint(max(0, commits - 2000), commits - 1)]
    for j in range(rnd.randint(1, 5)):
        tip = commit(f"refs/heads/branch-{b:03d}", tip, [(p, blob()) for p in rnd.sample(paths, min(3, len(paths)))], commits + b * 5 + j, f"branch {b} {j}")
for t in range(ntag):
    m = f"tag {t}".encode()
    out.write(b"tag v%d\nfrom %s\ntagger gen <gen@example.org> %d +0000\ndata %d\n%s\n" % (t, main[rnd.randint(0, commits - 1)], t0, len(m), m))
out.write(b"done\n")
