package runners_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/Trones21/noCRUD/go/nocrud"
	"github.com/Trones21/noCRUD/go/runners"
)

// backendOnPort stands up a backend that refuses /api/locked/ with a 403, and
// returns runner options whose stub provisioning points every flow at it.
func backendOnPort(t *testing.T) runners.Options {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/locked/" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"detail":"CSRF Failed"}`)
			return
		}
		io.WriteString(w, `{"id":1}`)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	opts := stubbed(io.Discard)
	opts.Provision = func(ctx context.Context, flowName string, w io.Writer) (*nocrud.Env, error) {
		return &nocrud.Env{DBName: "db_" + flowName, AppPort: port}, nil
	}
	return opts
}

func TestFailedFlowCarriesItsLastExchange(t *testing.T) {
	opts := backendOnPort(t)
	opts.Parallel = true

	results := runners.Run(context.Background(), []nocrud.Flow{
		flow("fails", func(c *nocrud.Ctx) (any, error) {
			client := nocrud.Must(c.NewClient())
			client.SetHeader("X-CSRFToken", "wrong")
			nocrud.Must(client.Post("fine", map[string]any{"a": 1}, true))
			return client.Post("locked", map[string]any{"title": "x"}, true)
		}),
		flow("passes", func(c *nocrud.Ctx) (any, error) {
			client := nocrud.Must(c.NewClient())
			return client.Post("fine", nil, true)
		}),
	}, opts)

	ex := results[0].LastExchange
	if ex == nil {
		t.Fatal("failed flow has no last exchange")
	}
	if ex.Request.Method != "POST" || ex.Request.Headers["X-Csrftoken"] != "wrong" || ex.Request.Body != `{"title":"x"}` {
		t.Errorf("request not recorded as sent: %+v", ex.Request)
	}
	if ex.Response == nil || ex.Response.Status != 403 || ex.Response.Reason != "Forbidden" || ex.Response.Body != `{"detail":"CSRF Failed"}` {
		t.Errorf("response not recorded as received: %+v", ex.Response)
	}

	if results[1].LastExchange != nil {
		t.Error("a passing flow should not carry an exchange")
	}
}

func TestPanickingFlowCarriesItsLastExchange(t *testing.T) {
	opts := backendOnPort(t)
	opts.Parallel = true // serial ignores Provision and uses the process env

	results := runners.Run(context.Background(), []nocrud.Flow{
		flow("panics", func(c *nocrud.Ctx) (any, error) {
			client := nocrud.Must(c.NewClient())
			nocrud.Must(client.Post("locked", nil, true)) // Must panics on the 403
			return nil, nil
		}),
	}, opts)

	if ex := results[0].LastExchange; ex == nil || ex.Response == nil || ex.Response.Status != 403 {
		t.Errorf("panicking flow's exchange = %+v", results[0].LastExchange)
	}
}
