package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/kushalk47/serverless-shortener/internal/api"
	"github.com/kushalk47/serverless-shortener/internal/fakes"
	"github.com/kushalk47/serverless-shortener/internal/model"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
)

type env struct {
	h   *api.Handler
	st  *fakes.MemStore
	pub *fakes.MemPublisher
}

func newEnv() env {
	st, pub := fakes.NewMemStore(), &fakes.MemPublisher{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := shortener.New(st, pub, log)
	svc.Now = func() time.Time { return time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) }
	return env{h: &api.Handler{Svc: svc, Log: log, BaseURL: "https://sho.rt/"}, st: st, pub: pub}
}

func withUser(req events.APIGatewayV2HTTPRequest, sub string) events.APIGatewayV2HTTPRequest {
	req.RequestContext.Authorizer = &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
		JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"sub": sub}},
	}
	return req
}

func TestCreateReturns201(t *testing.T) {
	e := newEnv()
	resp, _ := e.h.Create(context.Background(), events.APIGatewayV2HTTPRequest{
		Body: `{"url":"https://example.com/long","alias":"docs","ttl_seconds":3600}`,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(resp.Body), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["code"] != "docs" || raw["short_url"] != "https://sho.rt/docs" || resp.Headers["Location"] != "https://sho.rt/docs" {
		t.Fatalf("unexpected response %s / %v", resp.Body, resp.Headers)
	}
	if raw["expires_at"] == nil {
		t.Fatal("expires_at missing")
	}
}

func TestCreateUsesJWTSubAsOwner(t *testing.T) {
	e := newEnv()
	req := withUser(events.APIGatewayV2HTTPRequest{Body: `{"url":"https://example.com","alias":"mine"}`}, "user-7")
	if resp, _ := e.h.Create(context.Background(), req); resp.StatusCode != 201 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if e.st.Links["mine"].Owner != "user-7" {
		t.Fatalf("owner %q", e.st.Links["mine"].Owner)
	}
}

func TestCreateBase64Body(t *testing.T) {
	e := newEnv()
	resp, _ := e.h.Create(context.Background(), events.APIGatewayV2HTTPRequest{
		IsBase64Encoded: true,
		Body:            base64.StdEncoding.EncodeToString([]byte(`{"url":"https://example.com"}`)),
	})
	if resp.StatusCode != 201 {
		t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestCreateErrors(t *testing.T) {
	e := newEnv()
	e.st.Links["taken"] = model.Link{Code: "taken"}
	tests := []struct {
		name string
		req  events.APIGatewayV2HTTPRequest
		want int
	}{
		{"not json", events.APIGatewayV2HTTPRequest{Body: "nope"}, 400},
		{"bad base64", events.APIGatewayV2HTTPRequest{IsBase64Encoded: true, Body: "%%%"}, 400},
		{"bad url", events.APIGatewayV2HTTPRequest{Body: `{"url":"ftp://x"}`}, 400},
		{"bad alias", events.APIGatewayV2HTTPRequest{Body: `{"url":"https://x.io","alias":"a"}`}, 400},
		{"taken alias", events.APIGatewayV2HTTPRequest{Body: `{"url":"https://x.io","alias":"taken"}`}, 409},
		{"too large", events.APIGatewayV2HTTPRequest{Body: string(make([]byte, 9000))}, 413},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if resp, _ := e.h.Create(context.Background(), tt.req); resp.StatusCode != tt.want {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tt.want, resp.Body)
			}
		})
	}
}

func TestCreateStoreFailureIs500WithoutLeak(t *testing.T) {
	e := newEnv()
	e.st.Err = errors.New("secret internal detail")
	resp, _ := e.h.Create(context.Background(), events.APIGatewayV2HTTPRequest{Body: `{"url":"https://example.com"}`})
	if resp.StatusCode != 500 || resp.Body != `{"error":"internal error"}` {
		t.Fatalf("status %d body %s", resp.StatusCode, resp.Body)
	}
}

func TestRedirect(t *testing.T) {
	e := newEnv()
	e.st.Links["abc"] = model.Link{Code: "abc", URL: "https://example.com/x"}
	resp, _ := e.h.Redirect(context.Background(), events.APIGatewayV2HTTPRequest{
		PathParameters: map[string]string{"code": "abc"},
		Headers:        map[string]string{"referer": "https://news.example", "user-agent": "curl"},
	})
	if resp.StatusCode != 302 || resp.Headers["Location"] != "https://example.com/x" {
		t.Fatalf("status %d headers %v", resp.StatusCode, resp.Headers)
	}
	if len(e.pub.Events) != 1 || e.pub.Events[0].Referer != "https://news.example" || e.pub.Events[0].UserAgent != "curl" {
		t.Fatalf("click not recorded: %+v", e.pub.Events)
	}
}

func TestRedirectMissingAndExpired(t *testing.T) {
	e := newEnv()
	past := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e.st.Links["old"] = model.Link{Code: "old", URL: "https://e.com", ExpiresAt: &past}
	for code, want := range map[string]int{"nope": 404, "old": 410} {
		resp, _ := e.h.Redirect(context.Background(), events.APIGatewayV2HTTPRequest{PathParameters: map[string]string{"code": code}})
		if resp.StatusCode != want {
			t.Errorf("%s: status %d, want %d", code, resp.StatusCode, want)
		}
	}
}

func TestStatsRoute(t *testing.T) {
	e := newEnv()
	e.st.Links["abc"] = model.Link{Code: "abc", URL: "https://e.com", Owner: shortener.AnonymousOwner}
	e.st.Counts["abc"] = map[string]int64{"2026-12-29": 4, "2026-12-30": 6}
	resp, _ := e.h.Route(context.Background(), events.APIGatewayV2HTTPRequest{
		RouteKey:       "GET /links/{code}/stats",
		PathParameters: map[string]string{"code": "abc"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
	}
	var got struct {
		Total int64              `json:"total_clicks"`
		Daily []model.DailyCount `json:"daily"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &got); err != nil || got.Total != 10 || len(got.Daily) != 2 {
		t.Fatalf("bad body %s (%v)", resp.Body, err)
	}
}

func TestStatsErrors(t *testing.T) {
	e := newEnv()
	e.st.Links["priv"] = model.Link{Code: "priv", Owner: "u1"}
	e.st.Links["pub"] = model.Link{Code: "pub", Owner: shortener.AnonymousOwner}
	call := func(code, from string, user string) int {
		req := events.APIGatewayV2HTTPRequest{
			RouteKey:              "GET /links/{code}/stats",
			PathParameters:        map[string]string{"code": code},
			QueryStringParameters: map[string]string{"from": from},
		}
		if user != "" {
			req = withUser(req, user)
		}
		resp, _ := e.h.Route(context.Background(), req)
		return resp.StatusCode
	}
	if got := call("ghost", "", ""); got != 404 {
		t.Errorf("missing: %d", got)
	}
	if got := call("priv", "", "u2"); got != 403 {
		t.Errorf("other user: %d", got)
	}
	if got := call("priv", "", "u1"); got != 200 {
		t.Errorf("owner: %d", got)
	}
	if got := call("pub", "garbage", ""); got != 400 {
		t.Errorf("bad range: %d", got)
	}
}

func TestListRoute(t *testing.T) {
	e := newEnv()
	e.st.Links["a"] = model.Link{Code: "a", Owner: "u1"}
	req := events.APIGatewayV2HTTPRequest{RouteKey: "GET /links"}
	if resp, _ := e.h.Route(context.Background(), req); resp.StatusCode != 403 {
		t.Fatalf("anonymous list: %d", resp.StatusCode)
	}
	resp, _ := e.h.Route(context.Background(), withUser(req, "u1"))
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestUnknownRoute(t *testing.T) {
	e := newEnv()
	if resp, _ := e.h.Route(context.Background(), events.APIGatewayV2HTTPRequest{RouteKey: "DELETE /x"}); resp.StatusCode != 404 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestBaseURLFallsBackToRequestDomain(t *testing.T) {
	e := newEnv()
	e.h.BaseURL = ""
	req := events.APIGatewayV2HTTPRequest{Body: `{"url":"https://example.com","alias":"abc"}`}
	req.RequestContext.DomainName = "abc123.execute-api.us-east-1.amazonaws.com"
	resp, _ := e.h.Create(context.Background(), req)
	if resp.Headers["Location"] != "https://abc123.execute-api.us-east-1.amazonaws.com/abc" {
		t.Fatalf("location %q", resp.Headers["Location"])
	}
}
