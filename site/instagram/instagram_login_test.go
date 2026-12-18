package instagram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestLoginCookies(t *testing.T) {
	var gotSession, gotCSRF string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("sessionid"); err == nil {
			gotSession = c.Value
		}
		gotCSRF = r.Header.Get("X-CSRFToken")
		http.NotFound(w, r)
	}))
	defer ts.Close()
	i := &Instagram{HTTPClient: ts.Client(), BaseURL: ts.URL}

	_, err := i.Resolve(context.Background(), "https://www.instagram.com/someone/", site.Options{})
	if !errors.Is(err, site.ErrAuthRequired) {
		t.Errorf("anonymous: err = %v, want ErrAuthRequired", err)
	}

	cookies := []*http.Cookie{
		{Domain: ".instagram.com", Name: "sessionid", Value: "s3"},
		{Domain: ".instagram.com", Name: "csrftoken", Value: "c5"},
		{Domain: ".example.com", Name: "sessionid", Value: "leak"},
	}
	_, err = i.Resolve(context.Background(), "https://www.instagram.com/someone/", site.Options{Cookies: cookies})
	if !errors.Is(err, site.ErrNotFound) {
		t.Errorf("logged in: err = %v, want ErrNotFound for a missing profile", err)
	}
	if gotSession != "s3" || gotCSRF != "c5" {
		t.Errorf("sent sessionid %q, csrf %q", gotSession, gotCSRF)
	}
}
