package web

import (
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	mcpPath = "/mcp"
	// resourceMetadataPath is where RFC 9728 puts the metadata of a resource, with the resource's own path after it.
	resourceMetadataPath = "/.well-known/oauth-protected-resource"
)

// MCPResource is the address of the portal's MCP server, which an access token for it names as its audience.
func MCPResource(publicURL string) string { return strings.TrimRight(publicURL, "/") + mcpPath }

// mcpOAuth serves the metadata that leads an agent from a bare 401 to the provider's sign-in, and gives the options
// that point at it, or nil when the portal's sign-in issues no access tokens.
func (s *server) mcpOAuth(r chi.Router) *auth.RequireBearerTokenOptions {
	b, ok := s.deps.SignIn.(Bearers)
	if !ok || s.cfg.PublicURL == "" {
		return nil
	}
	issuer, scopes := b.Authority()
	h := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource: MCPResource(s.cfg.PublicURL), AuthorizationServers: []string{issuer}, ScopesSupported: scopes,
		BearerMethodsSupported: []string{"header"}, ResourceName: "moor",
	})
	r.Handle(resourceMetadataPath, h)
	r.Handle(resourceMetadataPath+mcpPath, h)
	return &auth.RequireBearerTokenOptions{ResourceMetadataURL: strings.TrimRight(s.cfg.PublicURL, "/") + resourceMetadataPath + mcpPath}
}
