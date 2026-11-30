package domain

// presetTable is the data of the host preset: each row is hosts a task may reach when its group is on. A row with no
// paths passes every request, as an organisation's plain host list does; a row with paths lets GET and HEAD read
// only those. Hosts are written as in a rule, :80 for a plain HTTP host. A group may span rows. Nothing adds a
// credential, and a host a task holds a credential for gets paths. Add a host here, and nowhere else.
var presetTable = []presetRow{
	{"npm", []string{"registry.npmjs.org", "registry.yarnpkg.com"}, nil},
	{"pypi", []string{"pypi.org", "files.pythonhosted.org"}, nil},
	{"rubygems", []string{"rubygems.org", "index.rubygems.org"}, nil},
	{"crates", []string{"crates.io", "index.crates.io", "static.crates.io"}, nil},
	{"go-modules", []string{"proxy.golang.org", "sum.golang.org"}, nil},
	{"maven-central", []string{"repo.maven.apache.org", "repo1.maven.org"}, nil},
	{"gradle", []string{"plugins.gradle.org", "services.gradle.org", "downloads.gradle.org", "release-assets.githubusercontent.com"}, nil},
	{"gradle", []string{"github.com"}, []string{"/gradle/gradle-distributions/releases/download/**"}},
	{"google-maven", []string{"maven.google.com", "dl.google.com"}, nil},
	{"nuget", []string{"api.nuget.org", "globalcdn.nuget.org"}, nil},
	{"packagist", []string{"repo.packagist.org", "packagist.org", "getcomposer.org"}, nil},
	{"pub-dev", []string{"pub.dev"}, nil},
	{"cocoapods", []string{"cdn.cocoapods.org"}, nil},
	{"hex", []string{"hex.pm", "repo.hex.pm", "builds.hex.pm"}, nil},

	{"debian", []string{
		"deb.debian.org", "deb.debian.org:80", "security.debian.org", "security.debian.org:80",
		"archive.debian.org", "archive.debian.org:80",
	}, nil},
	{"ubuntu", []string{
		"archive.ubuntu.com", "archive.ubuntu.com:80", "security.ubuntu.com", "security.ubuntu.com:80",
		"ports.ubuntu.com", "ports.ubuntu.com:80", "old-releases.ubuntu.com", "old-releases.ubuntu.com:80",
	}, nil},
	{"alpine", []string{"dl-cdn.alpinelinux.org", "dl-cdn.alpinelinux.org:80"}, nil},
	{"postgresql-apt", []string{"apt.postgresql.org", "apt.postgresql.org:80"}, nil},
	{"nodesource", []string{"deb.nodesource.com", "rpm.nodesource.com"}, nil},

	{"docker-hub", []string{
		"registry-1.docker.io", "auth.docker.io", "production.cloudflare.docker.com", "production.cloudfront.docker.com",
		"docker-images-prod.6aa30f8b08e16409b46e0173d6de2f56.r2.cloudflarestorage.com",
	}, nil},
	{"ghcr", []string{"ghcr.io", "pkg-containers.githubusercontent.com"}, nil},
	{"quay", []string{"quay.io", "*.quay.io"}, nil},
	{"gcr", []string{"gcr.io", "*.gcr.io"}, nil},
	{"registry-k8s", []string{"registry.k8s.io", "cdn.registry.k8s.io", "k8s.gcr.io"}, nil},
	{"mcr", []string{"mcr.microsoft.com", "*.data.mcr.microsoft.com"}, nil},
	{"ecr-public", []string{"public.ecr.aws", "d5l0dvt14r5h8.cloudfront.net"}, nil},

	{"nodejs", []string{"nodejs.org", "unofficial-builds.nodejs.org"}, nil},
	{"python-builds", []string{"github.com"}, []string{"/astral-sh/python-build-standalone/releases/download/**", "/indygreg/python-build-standalone/releases/download/**"}},
	{"python-builds", []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"}, nil},
	{"uv", []string{"astral.sh", "releases.astral.sh"}, nil},
	{"mise", []string{"mise.jdx.dev", "mise-versions.jdx.dev", "mise.run"}, nil},
	{"rust", []string{"static.rust-lang.org", "sh.rustup.rs"}, nil},
	{"go-dl", []string{"go.dev", "dl.google.com"}, nil},
	{"playwright", []string{"cdn.playwright.dev", "playwright.download.prss.microsoft.com"}, nil},

	{"certificate-authorities", []string{
		"ocsp.digicert.com:80", "crl3.digicert.com:80", "crl4.digicert.com:80", "cacerts.digicert.com:80",
		"ocsp.pki.goog:80", "crl.pki.goog:80", "*.c.lencr.org:80",
	}, nil},
}
