package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPreviewBoundToConfigurationCredentialAndAdministrator(t *testing.T) {
	s := Store{Keys: testKeys(), Remote: &fakeRemote{}}
	secret := "preview-secret"
	in := ServiceInput{Service: Service{Name: "Preview", Mode: "public", Auth: "bearer", Endpoint: "https://mcp.example/mcp"}, Credential: &secret, TestOwner: "admin-a"}
	tools, token, err := s.Preview(context.Background(), in, "")
	if err != nil || len(tools) != 1 || token == "" {
		t.Fatal(err)
	}
	if strings.Contains(token, secret) {
		t.Fatal("credential in proof")
	}
	in.TestToken = token
	if _, err = s.checkedPreview(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	changed := in
	changed.Endpoint = "https://different.example/mcp"
	if _, err = s.checkedPreview(context.Background(), changed); err != ErrTestRequired {
		t.Fatal("reused proof at different endpoint", err)
	}
	changed = in
	changed.TestOwner = "admin-b"
	if _, err = s.checkedPreview(context.Background(), changed); err != ErrTestRequired {
		t.Fatal("proof crossed administrator boundary", err)
	}
	changed = in
	newSecret := "different-secret"
	changed.Credential = &newSecret
	if _, err = s.checkedPreview(context.Background(), changed); err != ErrTestRequired {
		t.Fatal("proof crossed credential boundary", err)
	}
	expired, _ := json.Marshal(previewProof{Digest: previewDigest(in, secret), Expires: time.Now().Add(-time.Minute).Unix(), Tools: tools})
	in.TestToken, _ = seal(s.Keys, scope("preview", in.TestOwner, in.ID, "v1"), expired, MaxResponseBytes/2)
	if _, err = s.checkedPreview(context.Background(), in); err != ErrTestRequired {
		t.Fatal("expired proof accepted", err)
	}
}
func TestPreviewSaveEnableAndDeleteCascade(t *testing.T) {
	s, _, owner, _, _ := testStore(t)
	ctx := context.Background()
	in := ServiceInput{Service: Service{Name: "Draft", Mode: "public", Auth: "none", Endpoint: "https://mcp.example/mcp", Enabled: true}, TestOwner: owner}
	if _, err := s.Save(ctx, in); err != ErrTestRequired {
		t.Fatal("enabled without testing", err)
	}
	in.Enabled = false
	saved, err := s.Save(ctx, in)
	if err != nil || saved.Enabled || saved.LastCheckStatus != "unchecked" {
		t.Fatal("pending service", err, saved)
	}
	if _, err = s.DB.Exec(`DELETE FROM mcp_services WHERE id=$1`, saved.ID); err != nil {
		t.Fatal(err)
	}
	_, in.TestToken, err = s.Preview(ctx, in, "")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	s.DB.QueryRow(`SELECT count(*) FROM mcp_services`).Scan(&count)
	if count != 0 {
		t.Fatal("preview persisted service")
	}
	in.Enabled = true
	saved, err = s.Save(ctx, in)
	if err != nil || !saved.Enabled || saved.LastCheckStatus != "connected" {
		t.Fatal("checked service", err, saved)
	}
	if err = s.Connect(ctx, owner, saved.ID, ConnectionInput{Version: saved.Version, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, saved.ID, saved.Version); err != nil {
		t.Fatal("delete failed", err)
	}
	s.DB.QueryRow(`SELECT count(*) FROM mcp_user_services WHERE service_id=$1`, saved.ID).Scan(&count)
	if count != 0 {
		t.Fatal("connection survived deletion")
	}
}
func TestPersonalPreviewRequiresTemporaryCredential(t *testing.T) {
	s := Store{Keys: testKeys(), Remote: &fakeRemote{}}
	in := ServiceInput{Service: Service{Name: "Personal", Mode: "personal", Auth: "bearer", Endpoint: "https://mcp.example/mcp"}}
	if _, _, err := s.Preview(context.Background(), in, ""); err != ErrCredentials {
		t.Fatal("personal configuration treated as passed test", err)
	}
	if _, _, err := s.Preview(context.Background(), in, "temporary-secret"); err != nil {
		t.Fatal(err)
	}
}
