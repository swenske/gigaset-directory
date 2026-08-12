package web_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestExportRequiresAuth(t *testing.T) {
	srv, client := newTestServer(t)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := client.Get(srv.URL + "/admin/contacts/export.vcf")
	if err != nil {
		t.Fatalf("GET export.vcf: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusSeeOther)
	}
	if loc := resp.Header.Get("Location"); loc != "/admin/login" {
		t.Errorf("Location = %q, want /admin/login", loc)
	}
}

func TestExportServesVCard(t *testing.T) {
	srv, client := newTestServer(t)
	if resp := login(t, srv, client, testPassword); resp != nil {
		resp.Body.Close()
	}

	createResp, err := client.PostForm(srv.URL+"/admin/contacts/new", url.Values{
		"first_name":   {"Alice"},
		"last_name":    {"Martin"},
		"number_type":  {"mobile", "home"},
		"number_value": {"0600000000", "0100000000"},
	})
	if err != nil {
		t.Fatalf("create POST: %v", err)
	}
	createResp.Body.Close()

	resp, err := client.Get(srv.URL + "/admin/contacts/export.vcf")
	if err != nil {
		t.Fatalf("GET export.vcf: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); ct != "text/vcard; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/vcard; charset=utf-8", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != `attachment; filename="contacts.vcf"` {
		t.Errorf("Content-Disposition = %q, want attachment; filename=\"contacts.vcf\"", cd)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	text := string(body)
	for _, want := range []string{"BEGIN:VCARD\r\n", "N:Martin;Alice\r\n", "TEL;CELL:0600000000\r\n", "TEL;HOME:0100000000\r\n", "END:VCARD\r\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("body missing %q:\n%s", want, text)
		}
	}
}
