package release

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.2.0", "0.1.0", true},
		{"0.1.1", "0.1.0", true},
		{"1.0.0", "0.9.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.2.0-rc.1", "0.1.0", true},
		{"0.2.0", "0.2.0-rc.1", true},
		{"0.2.0-rc.1", "0.2.0", false},
		{"latest", "0.1.0", false},
		{"0.2.0", "dev", false},
		{"1.2", "1.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestEmbedded(t *testing.T) {
	if parse(Version()) == nil {
		t.Fatalf("VERSION %q is not MAJOR.MINOR.PATCH", Version())
	}
	if Repository("") == "" {
		t.Fatal("REPOSITORY must be owner/name")
	}
	if Repository("me/fork") != "me/fork" || Repository("https://evil/x") != "" || Repository("a/b/c") != "" {
		t.Fatal("override validation")
	}
}

func TestCheck(t *testing.T) {
	var body string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/me/fork/releases/latest" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := NewChecker("me/fork")
	c.api = srv.URL

	body = `{"tag_name":"v99.0.0","html_url":"https://github.com/me/fork/releases/tag/v99.0.0","published_at":"2026-12-01T10:00:00Z"}`
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := c.Status()
	if !s.Update || s.Latest != "99.0.0" || s.URL == "" || s.Checked == nil || s.Published == nil {
		t.Fatalf("status %+v", s)
	}

	status = 500
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if !c.Status().Update {
		t.Fatal("failed check must keep the last known release")
	}

	status, body = 200, `{"tag_name":"v0.0.1","html_url":"javascript:alert(1)"}`
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Update || s.URL != "" {
		t.Fatalf("status %+v", s)
	}

	status = 404
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Latest != "" || s.Update || s.Checked == nil {
		t.Fatalf("status %+v", s)
	}
}
