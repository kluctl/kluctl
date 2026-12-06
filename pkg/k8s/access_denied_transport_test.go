package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kluctl/kluctl/lib/status"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
)

func newTestTraceContext(trace bool) (context.Context, func() []string) {
	var mu sync.Mutex
	var messages []string
	sh := status.NewSimpleStatusHandler(func(level status.Level, message string) {
		if level != status.LevelTrace {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		messages = append(messages, message)
	}, trace)
	ctx := status.NewContext(context.Background(), sh)
	return ctx, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), messages...)
	}
}

func TestWrapConfigWithAccessDeniedLogger_NilConfig(t *testing.T) {
	ctx, _ := newTestTraceContext(true)
	assert.Nil(t, WrapConfigWithAccessDeniedLogger(ctx, nil))
}

func TestAccessDeniedTransport_TraceDisabled(t *testing.T) {
	forbiddenBody := `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"secrets is forbidden","reason":"Forbidden","code":403}`
	unauthorizedBody := "unauthorized access"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/forbidden":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(forbiddenBody))
		case "/unauthorized":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(unauthorizedBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(false)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/forbidden", nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, forbiddenBody, string(body))

	req, err = http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/unauthorized", nil)
	require.NoError(t, err)
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	body, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, unauthorizedBody, string(body))

	assert.Empty(t, getTraces())
}

func TestAccessDeniedTransport_ForbiddenStatusPreservedForClientGo(t *testing.T) {
	statusMsg := `secrets is forbidden: User "alice" cannot list resource "secrets" in API group "" at the cluster scope`
	apiStatus := metav1.Status{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Status",
			APIVersion: "v1",
		},
		Status:  metav1.StatusFailure,
		Message: statusMsg,
		Reason:  metav1.StatusReasonForbidden,
		Code:    http.StatusForbidden,
	}
	payload, err := json.Marshal(apiStatus)
	require.NoError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	coreClient, err := corev1.NewForConfig(cfg)
	require.NoError(t, err)

	_, err = coreClient.Secrets("").List(ctx, metav1.ListOptions{})
	require.Error(t, err)
	assert.True(t, apierrors.IsForbidden(err), "expected Forbidden error, got: %v", err)
	assert.Contains(t, err.Error(), statusMsg)

	traces := getTraces()
	require.Len(t, traces, 1)
	assert.Equal(t, fmt.Sprintf("[ACCESS DENIED] GET %s/api/v1/secrets: %s", srv.URL, statusMsg), traces[0])
}

func TestAccessDeniedTransport_UnauthorizedNonJSON(t *testing.T) {
	rawBody := "plain text unauthorized response"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(rawBody))
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	targetURL := srv.URL + "/api/v1/pods"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, rawBody, string(body))

	traces := getTraces()
	require.Len(t, traces, 1)
	assert.Equal(t, fmt.Sprintf("[ACCESS DENIED] GET %s (401 Unauthorized)", targetURL), traces[0])
}

func TestAccessDeniedTransport_IgnoresNonAccessDeniedStatuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case "/notfound":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
		}
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{path: "/ok", status: http.StatusOK, body: "ok"},
		{path: "/notfound", status: http.StatusNotFound, body: "not found"},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+tc.path, nil)
		require.NoError(t, err)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, tc.status, resp.StatusCode)
		assert.Equal(t, tc.body, string(body))
	}

	assert.Empty(t, getTraces())
}

func TestAccessDeniedTransport_FallbackToStoredContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","message":"discovery forbidden","reason":"Forbidden","code":403}`))
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	targetURL := srv.URL + "/apis"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, targetURL, nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	traces := getTraces()
	require.Len(t, traces, 1)
	assert.Equal(t, fmt.Sprintf("[ACCESS DENIED] GET %s: discovery forbidden", targetURL), traces[0])
}

func TestAccessDeniedTransport_DoubleWrapDoesNotDuplicateLogs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","message":"configmaps is forbidden","reason":"Forbidden","code":403}`))
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	cfg = WrapConfigWithAccessDeniedLogger(ctx, cfg)

	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	targetURL := srv.URL + "/api/v1/configmaps"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	traces := getTraces()
	require.Len(t, traces, 1)
	assert.Equal(t, fmt.Sprintf("[ACCESS DENIED] GET %s: configmaps is forbidden", targetURL), traces[0])
}

func TestAccessDeniedTransport_LargeBodyPreserved(t *testing.T) {
	largeBody := strings.Repeat("x", maxAccessDeniedPeekBytes+4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(largeBody))
	}))
	defer srv.Close()

	ctx, getTraces := newTestTraceContext(true)
	cfg := WrapConfigWithAccessDeniedLogger(ctx, &rest.Config{Host: srv.URL})
	httpClient, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)

	targetURL := srv.URL + "/large"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()

	assert.Equal(t, largeBody, string(body))
	traces := getTraces()
	require.Len(t, traces, 1)
	assert.Equal(t, fmt.Sprintf("[ACCESS DENIED] GET %s (403 Forbidden)", targetURL), traces[0])
}
