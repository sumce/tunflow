package subscription

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	subscriptionFetchTimeout = 20 * time.Second
	maxSubscriptionRedirects = 5
	// Many subscription providers select their output format from the client
	// User-Agent. TunFlow parses Mihomo/Clash YAML, so present a Clash-compatible
	// Meta client identity instead of the former generic "TunFlow" string, which
	// made several providers return an HTML landing page or a base64 list.
	subscriptionUserAgent = "clash.meta"
)

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       subscriptionFetchTimeout,
		CheckRedirect: httpsRedirectPolicy,
	}
}

func httpsRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= maxSubscriptionRedirects {
		return errors.New("too many redirects")
	}
	if req.URL == nil || req.URL.Scheme != "https" {
		return errors.New("redirects must stay on https")
	}
	return nil
}

// validateSubscriptionURL accepts only HTTPS subscription endpoints. The URL
// may contain credentials or a token in its userinfo, path or query; those
// parts are never returned by the API or included in errors.
func validateSubscriptionURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", invalid("subscription URL is required")
	}
	if len(value) > 4096 {
		return "", invalid("subscription URL is too long")
	}
	if strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return "", invalid("subscription URL is invalid")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Hostname() == "" {
		return "", invalid("subscription URL must be a valid HTTPS URL")
	}
	return value, nil
}

func subscriptionSourceHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Host
}

func validateSubscriptionYAML(raw string) (string, error) {
	value := strings.TrimPrefix(raw, "\uFEFF")
	value = strings.TrimSpace(value)
	if value == "" {
		return "", invalid("subscription YAML is required")
	}
	if len(value) > MaxSubscriptionBytes {
		return "", invalid("subscription YAML is too large")
	}
	return value, nil
}

func fetchSubscription(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fetchError("subscription URL is invalid")
	}
	request.Header.Set("Accept", "application/yaml, text/yaml, text/plain, */*")
	request.Header.Set("User-Agent", subscriptionUserAgent)
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fetchError("subscription request timed out")
		}
		return nil, fetchError("subscription fetch failed")
	}
	defer response.Body.Close()
	if response.Request != nil && response.Request.URL != nil && response.Request.URL.Scheme != "https" {
		return nil, fetchError("subscription redirected away from HTTPS")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fetchError("subscription endpoint returned HTTP %d", response.StatusCode)
	}
	limited := io.LimitReader(response.Body, MaxSubscriptionBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ctx.Err()
		}
		return nil, fetchError("subscription response could not be read")
	}
	if len(data) > MaxSubscriptionBytes {
		return nil, fetchError("subscription response exceeds the %d MiB limit", MaxSubscriptionBytes>>20)
	}
	return data, nil
}

func ensureHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		return defaultHTTPClient()
	}
	copyClient := *client
	if copyClient.Timeout == 0 {
		copyClient.Timeout = subscriptionFetchTimeout
	}
	originalRedirect := copyClient.CheckRedirect
	copyClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := httpsRedirectPolicy(req, via); err != nil {
			return err
		}
		if originalRedirect != nil {
			return originalRedirect(req, via)
		}
		return nil
	}
	return &copyClient
}

func statusMessage(err error) string {
	if err == nil {
		return ""
	}
	var safe *safeError
	if errors.As(err, &safe) {
		return safe.Error()
	}
	return "subscription operation failed"
}
