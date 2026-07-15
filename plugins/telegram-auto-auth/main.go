package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
)

var pluginName = "pulse-telegram-auto-auth"

var ModifierRegisterer = registerer(pluginName)

type registerer string

// gatewayURL — базовый URL pulse-api для обмена initData → JWT.
var gatewayURL = getenv("PLUGIN_TG_AUTH_API_URL", "http://pulse-api:8080")
var enabled = getenv("PLUGIN_TG_AUTH_ENABLE", "false") == "true"

// RequestWrapper — интерфейс запроса KrakenD (структурный контракт, не импорт).
type RequestWrapper interface {
	Params() map[string]string
	Headers() map[string][]string
	Body() io.ReadCloser
	Method() string
	URL() *url.URL
	Query() url.Values
	Path() string
}

type modifiedRequest struct {
	RequestWrapper
	newBody io.ReadCloser
	headers map[string][]string
}

func (m *modifiedRequest) Body() io.ReadCloser          { return m.newBody }
func (m *modifiedRequest) Headers() map[string][]string { return m.headers }

func (registerer) RegisterLogger(v interface{}) {}

func (r registerer) RegisterModifiers(f func(
	name string,
	factory func(map[string]interface{}) func(interface{}) (interface{}, error),
	appliesToRequest bool,
	appliesToResponse bool,
)) {
	// true, false → модификатор запроса (request side).
	f(string(r), r.requestModifier, true, false)
}

func (r registerer) requestModifier(
	_ map[string]interface{},
) func(interface{}) (interface{}, error) {
	return func(input interface{}) (interface{}, error) {
		req, ok := input.(RequestWrapper)
		if !ok || !enabled {
			return input, nil
		}
		body, err := io.ReadAll(req.Body())
		if err != nil {
			return input, nil
		}
		token, err := exchangeInitData(context.Background(), body)
		if err != nil {
			// не смогли обменять — пропускаем как есть (бэкенд вернёт 401)
			return rebuild(req, body, nil), nil
		}
		return rebuild(req, body, map[string]string{
			"Authorization": "Bearer " + token,
		}), nil
	}
}

func exchangeInitData(ctx context.Context, body []byte) (string, error) {
	u := gatewayURL + "/v1/auth/telegram"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("call auth: %w", err)
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)
	// pulse-api отдаёт camelCase (auth.TokenPair: accessToken/refreshToken)
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("decode auth resp: %w", err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("empty accessToken")
	}
	return out.AccessToken, nil
}

func rebuild(req RequestWrapper, body []byte, extra map[string]string) *modifiedRequest {
	headers := make(map[string][]string, len(req.Headers()))
	for k, v := range req.Headers() {
		headers[k] = append([]string(nil), v...)
	}
	for k, v := range extra {
		headers[k] = []string{v}
	}
	return &modifiedRequest{
		RequestWrapper: req,
		newBody:        io.NopCloser(bytes.NewReader(body)),
		headers:        headers,
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {}
