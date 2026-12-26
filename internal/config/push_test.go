package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
)

func TestPushSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/handoff")
	t.Setenv("HANDOFF_SECRET", strings.Repeat("a", 32))
	if c, err := Load(); err != nil || c.APNS != nil || c.FCM != nil {
		t.Fatalf("unset: %v", err)
	}
	enc := func(k any) string {
		b, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}))
	}
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	t.Setenv("HANDOFF_APNS_KEY", strings.ReplaceAll(enc(ec), "\n", `\n`))
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "HANDOFF_APNS_KEY_ID") {
		t.Fatalf("half set: %v", err)
	}
	t.Setenv("HANDOFF_APNS_KEY_ID", "K")
	t.Setenv("HANDOFF_APNS_TEAM_ID", "T")
	t.Setenv("HANDOFF_APNS_TOPIC", "app.demo")
	acc, _ := json.Marshal(map[string]string{"project_id": "demo", "client_email": "a@b.test", "private_key": enc(rk)})
	t.Setenv("HANDOFF_FCM_SERVICE_ACCOUNT", string(acc))
	t.Setenv("HANDOFF_FCM_APP_ID", "1:2:android:3")
	t.Setenv("HANDOFF_FCM_API_KEY", "AIza")
	t.Setenv("HANDOFF_FCM_SENDER_ID", "2")
	c, err := Load()
	if err != nil || !c.APNS.Key.Equal(ec) || !c.FCM.Key.Equal(rk) || c.FCM.ProjectID != "demo" || c.FCM.SenderID != "2" {
		t.Fatalf("all set: %+v %v", c, err)
	}
	t.Setenv("HANDOFF_APNS_KEY", enc(rk))
	if _, err := Load(); err == nil {
		t.Fatal("the wrong type of key was accepted")
	}
}
