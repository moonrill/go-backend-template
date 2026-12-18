package auth_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/server"
	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSecretsNotRecorded(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	provider := sdk.NewTracerProvider(sdk.WithSpanProcessor(rec))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(old)
	var logs bytes.Buffer
	cfg := config.Config{Environment: "test", TracingEnabled: true, Security: config.SecurityConfig{OpsToken: strings.Repeat("x", 32)}}
	srv, err := server.New(cfg, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/swagger/doc.json?token=private-query", strings.NewReader(`{"password":"private-password"}`))
	r.Header.Set("Authorization", "Bearer private-access")
	r.Header.Set("Cookie", "session=private-cookie")
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, r)
	if w.Code != 401 || len(rec.Ended()) == 0 || logs.Len() == 0 {
		t.Fatalf("expected logged and traced 401, got %d", w.Code)
	}
	combined := logs.String() + w.Body.String()
	for _, span := range rec.Ended() {
		combined += fmt.Sprint(span.Name(), span.Attributes(), span.Events(), span.Status())
	}
	if strings.Contains(combined, "private-") {
		t.Fatal("credential in output")
	}
}
