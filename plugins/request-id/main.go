package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
)

var pluginName = "pulse-request-id"

// HandlerRegisterer — символ, который ищет KrakenD для HTTP-server-плагина.
var HandlerRegisterer = registerer(pluginName)

type registerer string

var reqID uint64
var prefix, _ = os.Hostname()

const (
	requestIDHeader = "X-Request-Id"
	cfRayHeader     = "CF-Ray"
)

func (registerer) RegisterLogger(v interface{}) {}

func (r registerer) RegisterHandlers(f func(
	name string,
	handler func(context.Context, map[string]interface{}, http.Handler) (http.Handler, error),
)) {
	f(string(r), r.registerHandler)
}

func (r registerer) registerHandler(_ context.Context, _ map[string]interface{},
	h http.Handler) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := req.Header.Get(requestIDHeader)
		if id == "" {
			if ray := req.Header.Get(cfRayHeader); ray != "" {
				id = ray
			} else {
				n := atomic.AddUint64(&reqID, 1)
				id = fmt.Sprintf("%s-KND-%06d", prefix, n)
			}
			req.Header.Set(requestIDHeader, id)
		}
		w.Header().Set(requestIDHeader, id)
		h.ServeHTTP(w, req)
	}), nil
}

func main() {}
