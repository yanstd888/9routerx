// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
)

func init() { Register("gitlab", refreshGitlab) }

func refreshGitlab(ctx context.Context, p *Params) (*TokenResult, error) {
	base := strings.TrimRight(p.ProviderSpecificData["baseUrl"], "/")
	if base == "" {
		base = "https://gitlab.com"
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "https" {
		return nil, fmt.Errorf("gitlab: invalid OAuth instance URL")
	}
	// baseUrl is connection-supplied and the token request carries the client
	// secret, so it passes the same gate as the GitLab login and PAT paths:
	// metadata endpoints unconditionally, private/loopback targets only under
	// the operator's opt-in. The guarded transport re-checks the resolved
	// address at dial time.
	if handlerutil.IsCloudMetadataURL(ctx, base) {
		return nil, fmt.Errorf("gitlab: OAuth instance URL is not allowed")
	}
	if !proxy.IsPrivateNetworkingAllowed() {
		if err := handlerutil.AssertPublicURLContext(ctx, base); err != nil {
			return nil, fmt.Errorf("gitlab: OAuth instance URL is not allowed")
		}
	}
	clientID := p.ProviderSpecificData["clientId"]
	clientSecret := p.ProviderSpecificData["clientSecret"]
	if clientID == "" {
		cfg := providers.KnownOAuthConfigs["gitlab"]
		clientID, clientSecret = cfg.ClientID, cfg.ClientSecret
	}
	if clientID == "" {
		return nil, fmt.Errorf("gitlab: OAuth client ID is required for refresh")
	}
	return NewStandardRefresher(base+"/oauth/token", clientID, clientSecret)(ctx, p)
}
