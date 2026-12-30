// Package api adapts API Gateway HTTP API (payload v2) events to the service.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/kushalk47/serverless-shortener/internal/shortener"
)

const maxBodyBytes = 8 << 10

// Handler holds the dependencies shared by all routes.
type Handler struct {
	Svc     *shortener.Service
	Log     *slog.Logger
	BaseURL string // e.g. https://sho.rt; falls back to the request's domain
}

type createRequest struct {
	URL        string `json:"url"`
	Alias      string `json:"alias"`
	TTLSeconds int64  `json:"ttl_seconds"`
}

type createResponse struct {
	Code      string     `json:"code"`
	ShortURL  string     `json:"short_url"`
	URL       string     `json:"url"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Create handles POST /links.
func (h *Handler) Create(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	body := req.Body
	if req.IsBase64Encoded {
		raw, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return errJSON(http.StatusBadRequest, "body is not valid base64"), nil
		}
		body = string(raw)
	}
	if len(body) > maxBodyBytes {
		return errJSON(http.StatusRequestEntityTooLarge, "body too large"), nil
	}
	var in createRequest
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		return errJSON(http.StatusBadRequest, "body must be JSON: {\"url\": \"...\"}"), nil
	}
	link, err := h.Svc.Create(ctx, shortener.CreateInput{
		URL:   in.URL,
		Alias: in.Alias,
		TTL:   time.Duration(in.TTLSeconds) * time.Second,
		Owner: caller(req),
	})
	if err != nil {
		return h.fail(err, "create failed"), nil
	}
	short := h.baseURL(req) + "/" + link.Code
	resp := jsonResp(http.StatusCreated, createResponse{Code: link.Code, ShortURL: short, URL: link.URL, ExpiresAt: link.ExpiresAt})
	resp.Headers["Location"] = short
	h.Log.Info("link created", "code", link.Code, "owner", link.Owner, "custom_alias", in.Alias != "")
	return resp, nil
}

// Redirect handles GET /{code}.
func (h *Handler) Redirect(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	code := req.PathParameters["code"]
	target, err := h.Svc.Resolve(ctx, code, shortener.ClickMeta{
		Referer:   req.Headers["referer"],
		UserAgent: req.Headers["user-agent"],
	})
	if err != nil {
		return h.fail(err, "resolve failed"), nil
	}
	return events.APIGatewayV2HTTPResponse{
		StatusCode: http.StatusFound,
		// 302 plus no-store so browsers and CDNs do not hide repeat clicks.
		Headers: map[string]string{"Location": target, "Cache-Control": "no-store"},
	}, nil
}

// Stats handles GET /links/{code}/stats?from=YYYY-MM-DD&to=YYYY-MM-DD.
func (h *Handler) Stats(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	st, err := h.Svc.Stats(ctx, caller(req), req.PathParameters["code"],
		req.QueryStringParameters["from"], req.QueryStringParameters["to"])
	if err != nil {
		return h.fail(err, "stats failed"), nil
	}
	return jsonResp(http.StatusOK, st), nil
}

// List handles GET /links (the caller's own links, via the owner GSI).
func (h *Handler) List(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	limit, _ := strconv.Atoi(req.QueryStringParameters["limit"])
	links, err := h.Svc.ListMine(ctx, caller(req), int32(limit))
	if err != nil {
		return h.fail(err, "list failed"), nil
	}
	return jsonResp(http.StatusOK, map[string]any{"links": links}), nil
}

// Route dispatches by route key for the Lambda that serves both read routes.
func (h *Handler) Route(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	switch req.RouteKey {
	case "GET /links":
		return h.List(ctx, req)
	case "GET /links/{code}/stats":
		return h.Stats(ctx, req)
	default:
		return errJSON(http.StatusNotFound, "not found"), nil
	}
}

// caller reads the user id from the JWT authorizer claims, if one is attached.
func caller(req events.APIGatewayV2HTTPRequest) string {
	if a := req.RequestContext.Authorizer; a != nil && a.JWT != nil {
		return a.JWT.Claims["sub"]
	}
	return ""
}

func (h *Handler) baseURL(req events.APIGatewayV2HTTPRequest) string {
	if h.BaseURL != "" {
		return strings.TrimRight(h.BaseURL, "/")
	}
	return "https://" + req.RequestContext.DomainName
}

func (h *Handler) fail(err error, msg string) events.APIGatewayV2HTTPResponse {
	switch {
	case errors.Is(err, shortener.ErrInvalidURL), errors.Is(err, shortener.ErrInvalidAlias),
		errors.Is(err, shortener.ErrInvalidTTL), errors.Is(err, shortener.ErrInvalidRange):
		return errJSON(http.StatusBadRequest, err.Error())
	case errors.Is(err, shortener.ErrAliasTaken):
		return errJSON(http.StatusConflict, err.Error())
	case errors.Is(err, shortener.ErrNotFound):
		return errJSON(http.StatusNotFound, err.Error())
	case errors.Is(err, shortener.ErrExpired):
		return errJSON(http.StatusGone, err.Error())
	case errors.Is(err, shortener.ErrForbidden):
		return errJSON(http.StatusForbidden, err.Error())
	}
	h.Log.Error(msg, "error", err)
	return errJSON(http.StatusInternalServerError, "internal error")
}

func jsonResp(status int, v any) events.APIGatewayV2HTTPResponse {
	b, err := json.Marshal(v)
	if err != nil {
		return events.APIGatewayV2HTTPResponse{StatusCode: http.StatusInternalServerError, Body: `{"error":"internal error"}`}
	}
	return events.APIGatewayV2HTTPResponse{
		StatusCode: status,
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       string(b),
	}
}

func errJSON(status int, msg string) events.APIGatewayV2HTTPResponse {
	return jsonResp(status, map[string]string{"error": msg})
}
