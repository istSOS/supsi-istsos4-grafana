package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	grafanaconfig "github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/ist-sos4/ist-sos4-grafana/pkg/models"
)

func newHTTPTestDatasource(t *testing.T, apiURL string, oauth bool) *Datasource {
	t.Helper()
	config := models.PluginSettings{APIURL: apiURL, AuthType: "anonymous"}
	if oauth {
		config.AuthType = "oauth2"
		config.OAuth2TokenURL = "Login"
		config.OAuth2RefreshURL = "Refresh"
		config.OAuth2Username = "test-user"
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := NewDatasource(context.Background(), backend.DataSourceInstanceSettings{
		JSONData:                data,
		DecryptedSecureJSONData: map[string]string{"oauth2Password": "test-password"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return instance.(*Datasource)
}

func TestSDKClientResponseLimits(t *testing.T) {
	t.Setenv("GF_DATAPROXY_RESPONSE_LIMIT", "")
	chunk := strings.Repeat("x", 64*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i <= fallbackResponseLimit/len(chunk); i++ {
			if _, err := fmt.Fprint(w, chunk); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	ctx := grafanaconfig.WithGrafanaConfig(context.Background(), grafanaconfig.NewGrafanaCfg(map[string]string{
		grafanaconfig.ResponseLimit: "128",
	}))
	api := newHTTPTestDatasource(t, server.URL, false)
	oauth := newHTTPTestDatasource(t, server.URL, true)
	for _, test := range []struct {
		name string
		ds   *Datasource
		ctx  context.Context
	}{
		{"API fallback", api, context.Background()},
		{"API Grafana limit", api, ctx},
		{"OAuth Grafana limit", oauth, ctx},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := test.ds.proxyGET(test.ctx, server.URL); !errors.Is(err, httpclient.ErrResponseBodyTooLarge) {
				t.Fatalf("expected SDK response limit error, got %v", err)
			}
		})
	}
}

func TestSDKClientRedirectsStayWithinAPIBase(t *testing.T) {
	var outside atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outside.Add(1)
	}))
	defer other.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/allowed":
			http.Redirect(w, r, "/api/done", http.StatusTemporaryRedirect)
		case "/api/path":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		case "/api/encoded-path":
			http.Redirect(w, r, "/api/%2e%2e/other", http.StatusTemporaryRedirect)
		case "/api/origin", "/api/Login", "/api/Refresh":
			http.Redirect(w, r, "/api/hop", http.StatusTemporaryRedirect)
		case "/api/hop":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/api/loop":
			http.Redirect(w, r, "/api/loop", http.StatusTemporaryRedirect)
		case "/api/done":
			w.WriteHeader(http.StatusNoContent)
		default:
			outside.Add(1)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	api := newHTTPTestDatasource(t, server.URL+"/api", false)
	status, destination, _, err := api.proxyGET(ctx, server.URL+"/api/allowed")
	if err != nil || status != http.StatusNoContent || destination != server.URL+"/api/done" {
		t.Fatalf("allowed redirect: got status %d, destination %q, error %v", status, destination, err)
	}
	for _, route := range []string{"path", "encoded-path", "origin", "loop"} {
		t.Run(route, func(t *testing.T) {
			if _, _, _, err := api.proxyGET(ctx, server.URL+"/api/"+route); err == nil {
				t.Fatal("expected redirect to be rejected")
			}
		})
	}
	oauth := newHTTPTestDatasource(t, server.URL+"/api", true)
	oauth.token = oauthToken{RefreshToken: "stale-refresh-token"}
	if _, _, _, err := oauth.proxyGET(ctx, server.URL+"/api/done"); !errors.Is(err, errAuthentication) {
		t.Fatalf("expected OAuth redirects to be rejected, got %v", err)
	}
	oauth.config.OAuth2TokenURL = other.URL + "/Login"
	if _, _, _, err := oauth.proxyGET(ctx, server.URL+"/api/done"); !errors.Is(err, errAuthentication) {
		t.Fatalf("expected out-of-scope OAuth endpoint to be rejected, got %v", err)
	}
	if got := outside.Load(); got != 0 {
		t.Fatalf("received %d requests outside the API base", got)
	}
}

func TestSDKClientFollowsAllowedOAuthAndPaginationRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/Login":
			http.Redirect(w, r, "/api/token", http.StatusTemporaryRedirect)
		case "/api/token":
			if r.Method != http.MethodPost || r.FormValue("password") != "test-password" {
				t.Error("token redirect did not preserve the OAuth request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"access_token":"test-token"}`)
		case "/api/Things", "/api/pages/first", "/api/pages/second":
			if r.Header.Get("Authorization") != "Bearer test-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/api/Things":
				http.Redirect(w, r, "/api/pages/first", http.StatusFound)
			case "/api/pages/first":
				fmt.Fprint(w, `{"value":[{"id":1}],"@iot.nextLink":"second"}`)
			case "/api/pages/second":
				fmt.Fprint(w, `{"value":[{"id":2}]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ds := newHTTPTestDatasource(t, server.URL+"/api", true)
	response, err := ds.getAllSensorThingsPages(context.Background(), server.URL+"/api/Things", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Value) != 2 {
		t.Fatalf("expected both pages after redirect, got %s", response.Value)
	}
}

func TestCheckHealthReturnsSafeMessages(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		oauth  bool
		want   string
	}{
		{"success", http.StatusOK, false, "Successfully connected to SensorThings API"},
		{"upstream error", http.StatusServiceUnavailable, false, "Connection failed"},
		{"connection refused", 0, false, "Connection failed"},
		{"API denied", http.StatusForbidden, false, "Authentication failed"},
		{"token denied", http.StatusUnauthorized, true, "Authentication failed"},
		{"malformed token", http.StatusOK, true, "Authentication failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			const upstreamDetail = "internal upstream detail"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				fmt.Fprint(w, upstreamDetail)
			}))
			defer server.Close()
			if test.status == 0 {
				server.Close()
			}
			ds := newHTTPTestDatasource(t, server.URL, test.oauth)
			result, err := ds.CheckHealth(context.Background(), &backend.CheckHealthRequest{})
			if err != nil || result.Message != test.want {
				t.Fatalf("got health result %+v, error %v, want %q", result, err, test.want)
			}
			if test.oauth {
				_, _, _, err := ds.proxyGET(context.Background(), server.URL)
				if err == nil || strings.Contains(err.Error(), upstreamDetail) {
					t.Fatalf("expected a sanitized token error, got %v", err)
				}
			}
		})
	}
}
