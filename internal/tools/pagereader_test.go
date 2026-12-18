package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeReader serves fastCRW's /v1/scrape (W10).
func fakeReader(t *testing.T, page string) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		m["path"] = r.URL.Path
		reqs = append(reqs, m)
		switch u, _ := m["url"].(string); {
		case r.URL.Path != "/v1/scrape":
			http.NotFound(w, r)
		case strings.HasSuffix(u, "/missing"):
			fmt.Fprint(w, `{"success":true,"data":{"markdown":"Not Found","metadata":{"title":"404","sourceURL":"`+u+`","statusCode":404}}}`)
		case strings.HasSuffix(u, "/broken"):
			w.WriteHeader(502)
			fmt.Fprint(w, `{"success":false,"error":"upstream <b>timed out</b>","errorCode":"timeout"}`)
		default:
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"markdown": page,
				"metadata": map[string]any{"title": "Example", "sourceURL": u, "url": u + "?final", "statusCode": 200}}})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func readerTools(t *testing.T, page string) (read func(string) string, daemon, reader *[]map[string]any) {
	d, dreqs := fakeDaemon(t, "daemon text")
	r, rreqs := fakeReader(t, page)
	tool := NewWeb(WebConfig{BaseURL: d.URL, ReaderURL: r.URL + "/"}).Tools()[1]
	return func(u string) string {
		return tool.Run(context.Background(), json.RawMessage(fmt.Sprintf(`{"url":%q}`, u)))
	}, dreqs, rreqs
}

func TestPageReaderReadsPages(t *testing.T) {
	read, daemon, reader := readerTools(t, "# Title\n\n"+strings.Repeat("word ", 5000))
	out := read("https://93.184.215.14/page")
	if !strings.HasPrefix(out, "Example\nhttps://93.184.215.14/page?final\n\n# Title") || !strings.Contains(out, "[more: read_page with offset") {
		t.Fatalf("read: %.300s", out)
	}
	if len(*daemon) != 0 {
		t.Fatalf("the daemon read the page too: %v", *daemon)
	}
	req := (*reader)[0]
	if req["renderJs"] != false || req["onlyMainContent"] != true || req["url"] != "https://93.184.215.14/page" {
		t.Fatalf("scrape request: %v", req)
	}
}

func TestPageReaderRefusesPrivateAddresses(t *testing.T) {
	read, _, reader := readerTools(t, "secret")
	for _, u := range []string{"http://127.0.0.1:3001/admin/", "http://localhost/", "http://10.0.0.5/", "http://169.254.169.254/latest/meta-data/",
		"http://[::1]/", "http://0x7f000001/"} {
		if out := read(u); !strings.HasPrefix(out, "read failed") || strings.Contains(out, "secret") {
			t.Errorf("%s: %s", u, out)
		}
	}
	if len(*reader) != 0 {
		t.Fatalf("private URLs reached the reader: %v", *reader)
	}
}

func TestPageReaderErrors(t *testing.T) {
	read, _, _ := readerTools(t, "")
	if out := read("https://93.184.215.14/missing"); out != "read failed: the page answered HTTP 404" {
		t.Errorf("404: %s", out)
	}
	if out := read("https://93.184.215.14/broken"); out != "read failed: upstream timed out" {
		t.Errorf("error: %s", out)
	}
}

func TestPageReaderInDeepSearch(t *testing.T) {
	d, _ := fakeDaemon(t, "daemon text")
	r, rreqs := fakeReader(t, strings.Repeat("é", 3000))
	w := NewWeb(WebConfig{BaseURL: d.URL, ReaderURL: r.URL})
	if got := w.daemon.page(context.Background(), "https://93.184.215.14/a", 1001); len(got) > 1001 || !strings.HasPrefix(got, "éé") {
		t.Fatalf("page: %d bytes", len(got))
	}
	if got := w.daemon.page(context.Background(), "http://127.0.0.1/", 1000); got != "" || len(*rreqs) != 1 {
		t.Fatalf("private page: %q, %d reader calls", got, len(*rreqs))
	}
}
