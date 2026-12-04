package realtime

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestExtractWSToken(t *testing.T) {
	app := fiber.New()
	app.Get("/ws-test", func(c *fiber.Ctx) error {
		return c.SendString(extractWSToken(c))
	})

	cases := []struct {
		name       string
		target     string
		authHeader string
		want       string
	}{
		{
			name:       "bearer header preferred over query",
			target:     "/ws-test?token=query-tok",
			authHeader: "Bearer header-tok",
			want:       "header-tok",
		},
		{
			name:       "case-insensitive bearer prefix",
			target:     "/ws-test",
			authHeader: "bearer lower-tok",
			want:       "lower-tok",
		},
		{
			name:   "fallback to query token",
			target: "/ws-test?token=query-only",
			want:   "query-only",
		},
		{
			name:   "missing both returns empty",
			target: "/ws-test",
			want:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test error: %v", err)
			}
			buf := make([]byte, 128)
			n, _ := resp.Body.Read(buf)
			got := string(buf[:n])
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
