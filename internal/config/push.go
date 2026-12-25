package config

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// APNS is Apple's push service, signed with a token key (.p8). Nil is off.
type APNS struct {
	Key                  *ecdsa.PrivateKey
	KeyID, TeamID, Topic string
}

// FCM is Google's push service (HTTP v1). Nil is off. The app's own values (AppID, APIKey, SenderID)
// aren't secret: the Android app starts Firebase from them.
type FCM struct {
	Key                            *rsa.PrivateKey
	Email, ProjectID               string
	AppID, APIKey, SenderID, KeyID string
}

func pemKey(s string) (any, error) {
	// An environment variable often can't hold line breaks, so \n stands for one.
	b, _ := pem.Decode([]byte(strings.ReplaceAll(s, `\n`, "\n")))
	if b == nil {
		return nil, errors.New("not a PEM private key")
	}
	return x509.ParsePKCS8PrivateKey(b.Bytes)
}

// envGroup reads settings that only make sense together: none set is off, some set is a mistake.
func envGroup(names ...string) ([]string, error) {
	vals, missing := make([]string, len(names)), []string{}
	for i, n := range names {
		if vals[i] = strings.TrimSpace(os.Getenv(n)); vals[i] == "" {
			missing = append(missing, n)
		}
	}
	switch len(missing) {
	case 0:
		return vals, nil
	case len(names):
		return nil, nil
	}
	return nil, fmt.Errorf("push notifications also need %s", strings.Join(missing, ", "))
}

func loadAPNS() (*APNS, error) {
	v, err := envGroup("HANDOFF_APNS_KEY", "HANDOFF_APNS_KEY_ID", "HANDOFF_APNS_TEAM_ID", "HANDOFF_APNS_TOPIC")
	if v == nil {
		return nil, err
	}
	k, err := pemKey(v[0])
	key, ok := k.(*ecdsa.PrivateKey)
	if err != nil || !ok {
		return nil, errors.New("HANDOFF_APNS_KEY must be the text of the .p8 key from Apple")
	}
	return &APNS{Key: key, KeyID: v[1], TeamID: v[2], Topic: v[3]}, nil
}

func loadFCM() (*FCM, error) {
	v, err := envGroup("HANDOFF_FCM_SERVICE_ACCOUNT", "HANDOFF_FCM_APP_ID", "HANDOFF_FCM_API_KEY", "HANDOFF_FCM_SENDER_ID")
	if v == nil {
		return nil, err
	}
	var acc struct {
		ProjectID string `json:"project_id"`
		KeyID     string `json:"private_key_id"`
		Key       string `json:"private_key"`
		Email     string `json:"client_email"`
	}
	bad := errors.New("HANDOFF_FCM_SERVICE_ACCOUNT must be the JSON of a service account key from Google")
	if json.Unmarshal([]byte(v[0]), &acc) != nil || acc.ProjectID == "" || acc.Email == "" {
		return nil, bad
	}
	k, err := pemKey(acc.Key)
	key, ok := k.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, bad
	}
	return &FCM{Key: key, KeyID: acc.KeyID, Email: acc.Email, ProjectID: acc.ProjectID, AppID: v[1], APIKey: v[2], SenderID: v[3]}, nil
}
