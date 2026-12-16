package geetest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func withTestGeetest(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	oldURL, oldClient := verifyURL, verifyClient
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		verifyURL, verifyClient = oldURL, oldClient
		server.Close()
	})
	verifyURL = server.URL + "/validate"
	verifyClient = server.Client()
}

func validParams() *Params {
	return &Params{
		LotNumber: "lot-1", CaptchaOutput: "output", PassToken: "pass", GenTime: "1700000000", CaptchaId: "id",
	}
}

func TestVerifyAcceptsSuccessAndRejectsFailure(t *testing.T) {
	var gotLot, gotSign string
	withTestGeetest(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotLot = r.Form.Get("lot_number")
		gotSign = r.Form.Get("sign_token")
		if r.Form.Get("captcha_id") != "id" || r.Form.Get("pass_token") != "pass" {
			t.Errorf("unexpected form values: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"success"}`))
	})
	if err := Verify(context.Background(), "id", "secret", validParams()); err != nil {
		t.Fatalf("success response: %v", err)
	}
	if gotLot != "lot-1" || len(gotSign) != 64 || strings.Contains(gotSign, "secret") {
		t.Fatalf("unexpected signature params lot=%q sign=%q", gotLot, gotSign)
	}

	withTestGeetest(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":"fail","reason":"invalid"}`))
	})
	if err := Verify(context.Background(), "id", "secret", validParams()); err == nil {
		t.Fatal("failed result must be rejected")
	}
}

func TestVerifyRejectsBadStatusAndOversizedResponse(t *testing.T) {
	withTestGeetest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"result":"success"}`))
	})
	if err := Verify(context.Background(), "id", "secret", validParams()); err == nil {
		t.Fatal("non-200 response must be rejected")
	}

	withTestGeetest(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":"success","reason":"` + strings.Repeat("x", maxResponseBytes+1) + `"}`))
	})
	if err := Verify(context.Background(), "id", "secret", validParams()); err == nil || !strings.Contains(err.Error(), "响应过大") {
		t.Fatalf("oversized response must be rejected, got %v", err)
	}
}
