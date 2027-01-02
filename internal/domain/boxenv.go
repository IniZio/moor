package domain

// BoxTrust points each tool at the certificate of a Box's proxy. A variable that replaces a tool's own roots takes the
// bundle, which holds the public roots too, and one that adds to them takes the certificate alone.
var BoxTrust = []EnvVar{
	{"SSL_CERT_FILE", "/ca/bundle.pem"},
	{"CURL_CA_BUNDLE", "/ca/bundle.pem"},
	{"GIT_SSL_CAINFO", "/ca/bundle.pem"},
	{"REQUESTS_CA_BUNDLE", "/ca/bundle.pem"},
	{"PIP_CERT", "/ca/bundle.pem"},
	{"AWS_CA_BUNDLE", "/ca/bundle.pem"},
	{"NODE_EXTRA_CA_CERTS", "/ca/ca.crt"},
	{"DENO_TLS_CA_STORE", "system"},
}

// BoxProxyEnv are the variables that send a tool in a Box through its proxy. Both schemes get the one address, as NuGet
// sends HTTPS to http_proxy.
func BoxProxyEnv(proxy string) []EnvVar {
	const direct = "localhost,127.0.0.1,::1"
	return []EnvVar{
		{"HTTPS_PROXY", proxy},
		{"https_proxy", proxy},
		{"YARN_HTTPS_PROXY", proxy},
		{"HTTP_PROXY", proxy},
		{"http_proxy", proxy},
		{"YARN_HTTP_PROXY", proxy},
		{"NO_PROXY", direct},
		{"no_proxy", direct},
	}
}

// EnvNames are the names of vars, in order.
func EnvNames(vars []EnvVar) []string {
	names := make([]string, len(vars))
	for i, v := range vars {
		names[i] = v.Name
	}
	return names
}
