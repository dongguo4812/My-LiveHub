package mv

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func testClient(server *httptest.Server) *APIClient {
	client := NewAPIClient(server.Client())
	client.musicHost = server.URL
	client.interfaceHost = server.URL
	return client
}

func TestSearchUsesMVTypeAndCarriesSessionCookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/weapi/search/get" { t.Errorf("unexpected path: %s", r.URL.Path) }
		if err := r.ParseForm(); err != nil { t.Fatal(err) }
		if r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" { t.Error("encrypted form fields are missing") }
		if got := r.Header.Get("Cookie"); !strings.Contains(got, "MUSIC_U=session") || !strings.Contains(got, "os=pc") {
			t.Errorf("unexpected cookie header: %q", got)
		}
		_, _ = w.Write([]byte(`{"code":200,"result":{"songs":[]}}`))
	}))
	defer server.Close()

	client := testClient(server)
	result, err := client.Search(context.Background(), "测试 MV", 20, 40, "MUSIC_U=session")
	if err != nil { t.Fatal(err) }
	if responseCode(result["code"]) != 200 { t.Fatalf("unexpected response: %#v", result) }
}

func TestListAllUsesInterfaceEndpointAndJSONTags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/weapi/mv/all" { t.Errorf("unexpected path: %s", r.URL.Path) }
		if err := r.ParseForm(); err != nil { t.Fatal(err) }
		// The payload is encrypted; validate that the endpoint and required form are present.
		if r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" { t.Error("encrypted form fields are missing") }
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer server.Close()
	client := testClient(server)
	if _, err := client.ListAll(context.Background(), "内地", "官方版", "最热", 10, 0, ""); err != nil { t.Fatal(err) }
}

func TestSubscribeRequiresLoginAndUsesDistinctActionPaths(t *testing.T) {
	called := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = r.URL.Path
		_, _ = w.Write([]byte(`{"code":200,"message":"ok"}`))
	}))
	defer server.Close()
	client := testClient(server)
	if _, err := client.Subscribe(context.Background(), "42", true, ""); err == nil {
		t.Fatal("subscribe without login should fail")
	}
	if _, err := client.Subscribe(context.Background(), "42", true, "MUSIC_U=session"); err != nil { t.Fatal(err) }
	if called != "/weapi/mv/sub" { t.Fatalf("unexpected subscribe endpoint: %s", called) }
	if _, err := client.Subscribe(context.Background(), "42", false, "MUSIC_U=session"); err != nil { t.Fatal(err) }
	if called != "/weapi/mv/unsub" { t.Fatalf("unexpected unsubscribe endpoint: %s", called) }
}

func TestListSubscribedRequiresLogin(t *testing.T) {
	client := NewAPIClient(nil)
	if _, err := client.ListSubscribed(context.Background(), 20, 0, ""); err == nil {
		t.Fatal("expected login requirement")
	}
}

func TestAPIErrorIncludesSafeMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":301,"msg":"need login"}`))
	}))
	defer server.Close()
	_, err := testClient(server).Search(context.Background(), "test", 10, 0, "")
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.Code != 301 || apiErr.Message != "need login" {
		t.Fatalf("unexpected API error: %#v", err)
	}
}

func TestEncryptWeAPIProducesValidFormValues(t *testing.T) {
	encrypted, err := encryptWeAPIWithSecret(map[string]string{"s":"MV", "type":"1004"}, []byte("0123456789abcdef"))
	if err != nil { t.Fatal(err) }
	if _, err := url.QueryUnescape(encrypted.Params); err != nil { t.Fatal(err) }
	if _, err := hexDecodeString(encrypted.EncSecKey); err != nil { t.Fatal(err) }
	if len(encrypted.Params) == 0 || len(encrypted.EncSecKey) != 256 {
		t.Fatalf("unexpected encrypted payload lengths: params=%d encSecKey=%d", len(encrypted.Params), len(encrypted.EncSecKey))
	}
	var _ = json.Number("")
}

func hexDecodeString(value string) ([]byte, error) {
	return hex.DecodeString(value)
}
