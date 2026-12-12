package service

import (
	"fmt"
	"maps"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
)

const (
	QuyaProxyPoolCredentialKey       = "quya_proxy_pool"
	QuyaProxyPoolScopeDevice         = "device"
	QuyaProxyPoolScopeConversation   = "conversation"
	QuyaProxyPoolSelectionRandom     = "random"
	QuyaProxyPoolSelectionRoundRobin = "round_robin"
	QuyaProxyPoolMaxURLs             = 128
	quyaProxyPoolMaxURLBytes         = 2048
)

type QuyaProxyPoolConfig struct {
	Enabled   bool
	Scope     string
	Selection string
	URLs      []string
}

func invalidQuyaPool(message string) error {
	return infraerrors.BadRequest("INVALID_QUYA_PROXY_POOL", message)
}

// ReadQuyaProxyPool accepts a hydrated account. Never interpret malformed or
// projected credentials as disabled: the caller must not fall back to direct.
func ReadQuyaProxyPool(account *Account) (*QuyaProxyPoolConfig, error) {
	if account == nil {
		return nil, nil
	}
	raw, has := account.Credentials[QuyaProxyPoolCredentialKey]
	if !has {
		return nil, nil
	}
	if obj, ok := raw.(map[string]any); ok && obj["enabled"] == false {
		return nil, nil
	}
	pool, err := parseQuyaPool(raw, nil)
	if err != nil {
		return nil, err
	}
	if !quyaPoolAccountType(account) {
		return nil, invalidQuyaPool("proxy pool requires an OpenAI OAuth account that owns its credentials")
	}
	return pool, nil
}

func quyaPoolAccountType(account *Account) bool {
	return account.Platform == PlatformOpenAI && account.Type == AccountTypeOAuth && !account.IsCredentialShadow()
}

func quyaPoolEditSnapshot(account *Account, nextType string) map[string]any {
	if account.IsCredentialShadow() || account.Platform != PlatformOpenAI || (account.Type != AccountTypeOAuth && nextType != AccountTypeOAuth) {
		return nil
	}
	return shallowCopyMap(account.Credentials)
}

// normalizeQuyaPoolForSave materializes omitted URLs from the stored config.
// The output is a fresh map: copying a redacted DTO back cannot wipe secrets.
func normalizeQuyaPoolForSave(account *Account, previous map[string]any) error {
	extra, err := sanitizeQuyaPoolExtra(account.Extra)
	if err != nil {
		return err
	}
	account.Extra = extra
	raw, has := account.Credentials[QuyaProxyPoolCredentialKey]
	if !has {
		return nil
	}
	if !quyaPoolAccountType(account) {
		return invalidQuyaPool("proxy pool can only be configured on an OpenAI OAuth account that owns its credentials")
	}
	old, _ := previous[QuyaProxyPoolCredentialKey].(map[string]any)
	pool, err := parseQuyaPool(raw, old)
	if err != nil {
		return err
	}
	account.Credentials = maps.Clone(account.Credentials)
	if !pool.Enabled && len(pool.URLs) == 0 {
		delete(account.Credentials, QuyaProxyPoolCredentialKey)
		return nil
	}
	account.Credentials[QuyaProxyPoolCredentialKey] = map[string]any{
		"enabled": pool.Enabled, "scope": pool.Scope, "selection": pool.Selection, "urls": pool.URLs,
	}
	return nil
}

// Older editors stored an empty, disabled pool in public account metadata.
// A patch containing only this marker has no settings to update. An explicitly
// empty map without the marker still means clear extra on a full account edit.
func sanitizeQuyaPoolExtra(extra map[string]any) (map[string]any, error) {
	raw, found := extra[QuyaProxyPoolCredentialKey]
	if !found {
		return extra, nil
	}
	pool, err := parseQuyaPool(raw, nil)
	if err != nil || pool.Enabled || len(pool.URLs) != 0 {
		return nil, invalidQuyaPool("configure the proxy pool in account credentials")
	}
	metadata, ok := raw.(map[string]any)
	if !ok {
		return nil, invalidQuyaPool("configure the proxy pool in account credentials")
	}
	if count, present := metadata["url_count"]; present && count != 0 && count != float64(0) {
		return nil, invalidQuyaPool("configure the proxy pool in account credentials")
	}
	if len(extra) == 1 {
		return nil, nil
	}
	clean := maps.Clone(extra)
	delete(clean, QuyaProxyPoolCredentialKey)
	return clean, nil
}

// QuyaProxyPoolSummary is the only representation emitted by ordinary admin
// DTOs. A corrupt field must never be echoed (even through scope/selection).
func QuyaProxyPoolSummary(raw any) map[string]any {
	pool, err := parseQuyaPool(raw, nil)
	if err != nil {
		return nil
	}
	return map[string]any{"enabled": pool.Enabled, "scope": pool.Scope, "selection": pool.Selection, "url_count": len(pool.URLs)}
}

func parseQuyaPool(raw any, previous map[string]any) (*QuyaProxyPoolConfig, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, invalidQuyaPool("proxy pool must be an object")
	}
	for key := range obj {
		switch key {
		case "enabled", "scope", "selection", "urls", "url_count": // url_count is a read-only summary
		default:
			return nil, invalidQuyaPool("unknown proxy pool field")
		}
	}
	enabled, ok := obj["enabled"].(bool)
	if !ok {
		return nil, invalidQuyaPool("proxy pool enabled must be a boolean")
	}
	pool := &QuyaProxyPoolConfig{Enabled: enabled, Scope: QuyaProxyPoolScopeDevice, Selection: QuyaProxyPoolSelectionRandom}
	if v, has := obj["scope"]; has {
		pool.Scope, ok = v.(string)
		if !ok || (pool.Scope != QuyaProxyPoolScopeDevice && pool.Scope != QuyaProxyPoolScopeConversation) {
			return nil, invalidQuyaPool("invalid proxy pool binding scope")
		}
	}
	if v, has := obj["selection"]; has {
		pool.Selection, ok = v.(string)
		if !ok || (pool.Selection != QuyaProxyPoolSelectionRandom && pool.Selection != QuyaProxyPoolSelectionRoundRobin) {
			return nil, invalidQuyaPool("invalid proxy pool selection")
		}
	}
	v, has := obj["urls"]
	if !has {
		v, has = previous["urls"]
	}
	var urls []string
	if has {
		switch list := v.(type) {
		case []string:
			urls = list
		case []any:
			if len(list) > QuyaProxyPoolMaxURLs {
				return nil, invalidQuyaPool("proxy pool supports at most 128 URLs")
			}
			urls = make([]string, len(list))
			for i := range list {
				if urls[i], ok = list[i].(string); !ok {
					return nil, invalidQuyaPool(fmt.Sprintf("invalid proxy URL at line %d", i+1))
				}
			}
		default:
			return nil, invalidQuyaPool("proxy pool urls must be an array of strings")
		}
	}
	if len(urls) > QuyaProxyPoolMaxURLs || (enabled && len(urls) == 0) {
		return nil, invalidQuyaPool("an enabled proxy pool requires 1 to 128 URLs")
	}
	pool.URLs = make([]string, 0, len(urls))
	seen := make(map[string]bool, len(urls))
	for i, entry := range urls {
		rawURL := strings.TrimSpace(entry)
		id, valid := quyaPoolEndpoint(rawURL)
		if !valid {
			return nil, invalidQuyaPool(fmt.Sprintf("invalid proxy URL at line %d (expected scheme://[user:password@]host:port)", i+1))
		}
		if seen[id] {
			return nil, invalidQuyaPool(fmt.Sprintf("duplicate proxy URL at line %d", i+1))
		}
		seen[id] = true
		pool.URLs = append(pool.URLs, rawURL)
	}
	return pool, nil
}

func quyaPoolEndpoint(raw string) (string, bool) {
	// No paths, queries or fragments (including empty delimiters). Do not
	// propagate parsing errors: net/url errors may contain userinfo.
	if raw == "" || len(raw) > quyaProxyPoolMaxURLBytes || strings.ContainsAny(raw, "?#") || strings.IndexFunc(raw, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) >= 0 {
		return "", false
	}
	_, u, err := proxyurl.Parse(raw)
	if err != nil || u == nil || (u.Path != "" && u.EscapedPath() != "/") || strings.Count(raw, "@") > 1 {
		return "", false
	}
	u.Path = ""
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" {
		return "", false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", false
	}
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() {
			return "", false
		}
		host = addr.String()
	} else {
		host = strings.ToLower(host)
		if strings.ContainsAny(host, "[]%") {
			return "", false
		}
	}
	u.Host = net.JoinHostPort(host, strconv.FormatUint(n, 10))
	return u.String(), true
}
