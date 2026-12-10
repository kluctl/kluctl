package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/kluctl/kluctl/lib/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

const maxAccessDeniedPeekBytes = 16 * 1024

type accessDeniedRoundTripper struct {
	ctx  context.Context
	base http.RoundTripper
}

type peekReadCloser struct {
	io.Reader
	io.Closer
}

func WrapConfigWithAccessDeniedLogger(ctx context.Context, config *rest.Config) *rest.Config {
	if config == nil {
		return nil
	}
	cfg := rest.CopyConfig(config)
	cfg.Wrap(func(rt http.RoundTripper) http.RoundTripper {
		if _, ok := rt.(*accessDeniedRoundTripper); ok {
			return rt
		}
		return &accessDeniedRoundTripper{
			ctx:  ctx,
			base: rt,
		}
	})
	return cfg
}

func (rt *accessDeniedRoundTripper) WrappedRoundTripper() http.RoundTripper {
	return rt.base
}

func (rt *accessDeniedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}

	ctx := req.Context()
	if ctx == nil || !status.IsTraceEnabled(ctx) {
		ctx = rt.ctx
	}
	if ctx == nil || !status.IsTraceEnabled(ctx) {
		return resp, nil
	}

	var peek []byte
	if resp.Body != nil {
		peek, _ = io.ReadAll(io.LimitReader(resp.Body, maxAccessDeniedPeekBytes))
		resp.Body = &peekReadCloser{
			Reader: io.MultiReader(bytes.NewReader(peek), resp.Body),
			Closer: resp.Body,
		}
	}

	urlStr := ""
	if req.URL != nil {
		urlStr = req.URL.String()
	}

	var apiStatus metav1.Status
	if len(peek) > 0 && json.Unmarshal(peek, &apiStatus) == nil && apiStatus.Message != "" {
		status.Tracef(ctx, "[ACCESS DENIED] %s %s: %s", req.Method, urlStr, apiStatus.Message)
	} else {
		status.Tracef(ctx, "[ACCESS DENIED] %s %s (%s)", req.Method, urlStr, resp.Status)
	}

	return resp, nil
}
