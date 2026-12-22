package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PROPOSAL-148 S5: workspace-key errors are typed, extra headers reach the
// server, downloads carry the server's file name, the key goes on raw GETs.

func TestAPIErrorCarriesScopeMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "wsk_test" {
			t.Errorf("key not sent as X-API-Key: %q", r.Header.Get("X-API-Key"))
		}
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":"Insufficient permissions","code":"scope_missing","permission":"studio.run","message":"the key lacks studio.run"}`))
	}))
	defer srv.Close()
	c := NewClientWithToken(srv.URL, "", "wsk_test")
	err := c.Post("/api/v1/studio/flows/x/run", map[string]string{}, nil)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("want *APIError, got %T %v", err, err)
	}
	if ae.Status != 403 || ae.Code != "scope_missing" || ae.Permission != "studio.run" {
		t.Errorf("fields: %+v", ae)
	}
	if !strings.Contains(ae.Friendly(), `"studio.run"`) || !strings.Contains(ae.Friendly(), "Workspace API keys") {
		t.Errorf("friendly: %s", ae.Friendly())
	}
	if !strings.HasPrefix(err.Error(), "API error 403: ") {
		t.Errorf("Error() must keep the old shape, got %q", err.Error())
	}
}

func TestPostHSendsHeadersAndReturnsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != "teaser-v2" {
			t.Errorf("Idempotency-Key missing: %q", r.Header.Get("Idempotency-Key"))
		}
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"status":"rendering","run_id":"r1"}`))
	}))
	defer srv.Close()
	c := NewClientWithToken(srv.URL, "tok", "")
	var out struct {
		RunID string `json:"run_id"`
	}
	status, err := c.PostH("/run", map[string]string{"Idempotency-Key": "teaser-v2"}, map[string]string{"mode": "all"}, &out)
	if err != nil || status != 202 || out.RunID != "r1" {
		t.Errorf("status %d err %v out %+v", status, err, out)
	}
}

func TestDownloadReturnsTheServersFileName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="brief.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.4"))
	}))
	defer srv.Close()
	c := NewClientWithToken(srv.URL, "", "wsk_test")
	name, data, err := c.Download("/files/1")
	if err != nil || name != "brief.pdf" || string(data) != "%PDF-1.4" {
		t.Errorf("name %q data %q err %v", name, data, err)
	}
}

func TestDownloadRawCarriesTheAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "wsk_test" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := NewClientWithToken(srv.URL, "", "wsk_test")
	if _, err := c.DownloadRaw(srv.URL + "/x"); err != nil {
		t.Errorf("DownloadRaw with a key: %v", err)
	}
}

func TestUploadIsMultipartFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Errorf("no multipart 'file': %v", err)
			w.WriteHeader(400)
			return
		}
		defer f.Close()
		if h.Filename != "clip.mp4" {
			t.Errorf("filename %q", h.Filename)
		}
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"id":"a1","kind":"video"}`))
	}))
	defer srv.Close()
	c := NewClientWithToken(srv.URL, "tok", "")
	var out struct {
		ID string `json:"id"`
	}
	if err := c.Upload("/upload", "/tmp/x/clip.mp4", strings.NewReader("bytes"), &out); err != nil || out.ID != "a1" {
		t.Errorf("err %v out %+v", err, out)
	}
}
