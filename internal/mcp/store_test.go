package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"gopkg.in/mgo.v2/bson"
)

type fakeRemote struct {
	calls   atomic.Int32
	wait    bool
	started chan struct{}
}

func (f *fakeRemote) Discover(ctx context.Context, s Service, secret string) ([]Tool, error) {
	if secret == "bad" {
		return nil, ErrRemote
	}
	schema := json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"],"additionalProperties":false}`)
	return []Tool{{Name: "echo", Description: "identity " + secret, InputSchema: schema, SchemaDigest: digest(schema), Risk: "unknown"}}, nil
}
func (f *fakeRemote) Call(ctx context.Context, s Service, secret string, tool Tool, args json.RawMessage) (Result, error) {
	f.calls.Add(1)
	if f.wait {
		if f.started != nil {
			close(f.started)
		}
		<-ctx.Done()
		return Result{}, ctx.Err()
	}
	return Result{Text: "result for " + secret}, nil
}

func testStore(t *testing.T) (Store, *fakeRemote, string, string, string) {
	t.Helper()
	const dsn = "postgres://mcp_test:mcp_test@127.0.0.1:16433/mcp_test?sslmode=disable"
	if os.Getenv("GEMSNOTE_MCP_TEST_POSTGRES") != dsn {
		t.Skip("requires isolated MCP PostgreSQL on port 16433")
	}
	base, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "mcp_test_" + bson.NewObjectId().Hex()
	if _, err = base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	database, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(8)
	t.Cleanup(func() { database.Close(); base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); base.Close() })
	if _, err = database.Exec(`CREATE TABLE users(id CHAR(24) PRIMARY KEY,flag TEXT NOT NULL DEFAULT 'A');` + Schema); err != nil {
		t.Fatal(err)
	}
	a, b, c := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	if _, err = database.Exec(`INSERT INTO users(id) VALUES($1),($2),($3)`, a, b, c); err != nil {
		t.Fatal(err)
	}
	f := &fakeRemote{}
	return Store{DB: database, Keys: testKeys(), Remote: f}, f, a, b, c
}
func testService(t *testing.T, s Store, mode string) Service {
	t.Helper()
	secret := "public-secret"
	in := ServiceInput{Service: Service{Name: "service", Mode: mode, Endpoint: "https://mcp.example/mcp", Auth: "bearer", Enabled: true}}
	if mode == "public" {
		in.Credential = &secret
	}
	_, proof, err := s.Preview(context.Background(), in, "temporary-admin-test")
	if err != nil {
		t.Fatal(err)
	}
	in.TestToken = proof
	r, err := s.Save(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func noLimit(context.Context, string, string, string) (func(), error) { return func() {}, nil }
func testIdentity(context.Context) (bool, error)                      { return true, nil }

func TestPersonalCredentialIsolationAndAtomicEnable(t *testing.T) {
	s, _, a, b, c := testStore(t)
	ctx := context.Background()
	r := testService(t, s, "personal")
	alice, bob, bad := "alice-secret", "bob-secret", "bad"
	for _, v := range []struct{ owner, secret string }{{a, alice}, {b, bob}} {
		if err := s.Connect(ctx, v.owner, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &v.secret}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Connect(ctx, c, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &bad}); err != ErrRemote {
		t.Fatal("bad credential enabled", err)
	}
	if _, err := s.Tools(ctx, c, r.ID, false); err != ErrDenied {
		t.Fatal("unconfigured user access", err)
	}
	ta, err := s.Tools(ctx, a, r.ID, false)
	if err != nil || !strings.Contains(ta[0].Description, alice) {
		t.Fatal("alice", err, ta)
	}
	tb, err := s.Tools(ctx, b, r.ID, false)
	if err != nil || !strings.Contains(tb[0].Description, bob) || ta[0].Revision == tb[0].Revision {
		t.Fatal("bob isolation", err, tb)
	}
	if err := s.Connect(ctx, a, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &bad}); err != ErrRemote {
		t.Fatal(err)
	}
	if aa, err := s.access(ctx, a, r.ID); err != nil || aa.secret != alice {
		t.Fatal("failed update lost old credential", err)
	}
	var cipherA, cipherB string
	s.DB.QueryRow(`SELECT credential FROM mcp_user_services WHERE user_id=$1`, a).Scan(&cipherA)
	s.DB.QueryRow(`SELECT credential FROM mcp_user_services WHERE user_id=$1`, b).Scan(&cipherB)
	if cipherA == cipherB || strings.Contains(cipherA, alice) {
		t.Fatal("plaintext credentials")
	}
	s.DB.Exec(`UPDATE mcp_user_services SET credential=$2 WHERE user_id=$1`, a, cipherB)
	if _, err := s.access(ctx, a, r.ID); err != ErrCredentials {
		t.Fatal("credential swapped across accounts", err)
	}
	s.DB.Exec(`UPDATE mcp_user_services SET credential=$2 WHERE user_id=$1`, a, cipherA)
	list, err := s.List(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), cipherA) || strings.Contains(string(raw), alice) || strings.Contains(string(raw), r.Endpoint) {
		t.Fatal("sensitive DTO")
	}
	r.Name = "renamed"
	updated, err := s.Save(ctx, ServiceInput{Service: r})
	if err != nil {
		t.Fatal(err)
	}
	if aa, err := s.access(ctx, a, r.ID); err != nil || aa.secret != alice {
		t.Fatal("label change invalidated credential", err)
	}
	updated.Endpoint = "https://other.example/mcp"
	updated.Enabled = false
	updated, err = s.Save(ctx, ServiceInput{Service: updated})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.access(ctx, a, r.ID); err != ErrDenied {
		t.Fatal("old credential sent to new endpoint", err)
	}
	if err := s.Connect(ctx, a, r.ID, ConnectionInput{Version: updated.Version, Enabled: true}); err != ErrDenied {
		t.Fatal("old credential reuse", err)
	}
	if err := s.ClearCredential(ctx, b, r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPublicApprovalAndDurableIdempotency(t *testing.T) {
	s, remote, a, b, _ := testStore(t)
	ctx := context.Background()
	r := testService(t, s, "public")
	tested, err := s.Test(ctx, r.ID, r.Version)
	if err != nil || len(tested) != 1 {
		t.Fatal(err)
	}
	for _, owner := range []string{a, b} {
		if err = s.Connect(ctx, owner, r.ID, ConnectionInput{Version: r.Version, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	tools, err := s.Tools(ctx, a, r.ID, false)
	if err != nil || len(tools) != 0 {
		t.Fatal("unapproved tool exposed", err)
	}
	r, err = s.SetPolicies(ctx, r.ID, r.Version, []ToolPolicy{{Name: tested[0].Name, Allowed: true, Risk: "read", SchemaDigest: tested[0].SchemaDigest}})
	if err != nil {
		t.Fatal(err)
	}
	tools, err = s.Tools(ctx, a, r.ID, false)
	if err != nil || len(tools) != 1 || tools[0].Risk != "read" {
		t.Fatal("approved tool", err, tools)
	}
	in := CallInput{ID: bson.NewObjectId().Hex(), ServiceID: r.ID, Tool: "echo", Revision: tools[0].Revision, Arguments: json.RawMessage(`{"text":"hello"}`)}
	for i := 0; i < 2; i++ {
		receipt, err := s.Call(ctx, a, in, noLimit, testIdentity)
		if err != nil || receipt.Status != "completed" || receipt.Result == nil {
			t.Fatal("call", err, receipt)
		}
	}
	if remote.calls.Load() != 1 {
		t.Fatal("duplicate business call", remote.calls.Load())
	}
	if _, err := s.Receipt(ctx, b, in.ID); err != ErrNotFound {
		t.Fatal("cross-account result", err)
	}
	in.Arguments = json.RawMessage(`{"text":"different"}`)
	if _, err := s.Call(ctx, a, in, noLimit, testIdentity); err != ErrConflict {
		t.Fatal("ID reused", err)
	}
	in.ID = bson.NewObjectId().Hex()
	in.Arguments = json.RawMessage(`{"text":"new"}`)
	r.Name = "changed"
	if _, err := s.Save(ctx, ServiceInput{Service: r}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call(ctx, a, in, noLimit, testIdentity); err != ErrConflict {
		t.Fatal("old revision", err)
	}
	var cipher string
	s.DB.QueryRow(`SELECT result FROM mcp_call_receipts WHERE user_id=$1`, a).Scan(&cipher)
	if strings.Contains(cipher, "result for") {
		t.Fatal("plaintext result")
	}
	s.DB.Exec(`UPDATE mcp_call_receipts SET expires_at=now()-interval '1 second'`)
	if err := s.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	s.DB.QueryRow(`SELECT count(*) FROM mcp_call_receipts WHERE result<>''`).Scan(&count)
	if count != 0 {
		t.Fatal("expired results retained")
	}
}

func TestCancelAndUnknownResultNeverReplay(t *testing.T) {
	s, remote, a, _, _ := testStore(t)
	ctx := context.Background()
	r := testService(t, s, "personal")
	secret := "alice"
	if err := s.Connect(ctx, a, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &secret}); err != nil {
		t.Fatal(err)
	}
	tools, err := s.Tools(ctx, a, r.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	in := CallInput{ID: bson.NewObjectId().Hex(), ServiceID: r.ID, Tool: "echo", Revision: tools[0].Revision, Arguments: json.RawMessage(`{"text":"hello"}`)}
	remote.wait = true
	remote.started = make(chan struct{})
	done := make(chan Receipt, 1)
	go func() {
		r, e := s.Call(ctx, a, in, noLimit, testIdentity)
		if e != nil {
			t.Error(e)
		}
		done <- r
	}()
	select {
	case <-remote.started:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not start")
	}
	if err := s.Cancel(ctx, a, in.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case receipt := <-done:
		if receipt.Status != "unknown" {
			t.Fatal("unknown result not preserved", receipt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel not observed")
	}
	if _, err := s.Call(ctx, a, in, noLimit, testIdentity); err != nil {
		t.Fatal(err)
	}
	if remote.calls.Load() != 1 {
		t.Fatal("cancelled business call replayed")
	}
}

func TestServiceControlsCheckStateAndPersonalToolRestrictions(t *testing.T) {
	s, _, owner, _, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.DB.Exec(ServiceControlSchema); err != nil {
		t.Fatal("idempotent control migration", err)
	}
	r := testService(t, s, "public")
	r.TimeoutSeconds = 5
	r.Concurrency = 1
	r.DailyCalls = 2
	r, err := s.Save(ctx, ServiceInput{Service: r})
	if err != nil {
		t.Fatal(err)
	}
	if r.Timeout() != 5*time.Second || r.LastCheckStatus != "connected" || r.LastCheckedAt == nil {
		t.Fatal("default check state", r)
	}
	if _, err = s.Test(ctx, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	checked, _, err := s.AdminDetails(ctx, r.ID)
	if err != nil || checked.LastCheckStatus != "connected" || checked.LastCheckedAt == nil {
		t.Fatal("check state not persisted", err, checked)
	}
	checked.Name = "renamed"
	checked.LastCheckStatus = "unavailable"
	checked.LastCheckedAt = nil
	r, err = s.Save(ctx, ServiceInput{Service: checked})
	if err != nil || r.LastCheckStatus != "connected" || r.LastCheckedAt == nil {
		t.Fatal("display edit or forged status changed check", err, r)
	}
	bad := "bad"
	r.Enabled = false
	r, err = s.Save(ctx, ServiceInput{Service: r, Credential: &bad})
	if err != nil {
		t.Fatal(err)
	}
	if r.LastCheckStatus != "unchecked" || r.LastCheckedAt != nil {
		t.Fatal("credential rotation retained old check")
	}
	if _, err = s.Test(ctx, r.ID, r.Version); err != ErrRemote {
		t.Fatal("bad credential check", err)
	}
	r, _, err = s.AdminDetails(ctx, r.ID)
	if err != nil || r.LastCheckStatus != "unavailable" || r.LastCheckedAt == nil {
		t.Fatal("failed check not recorded", err)
	}
	for _, timeout := range []int{1, 4, 31} {
		invalid := r
		invalid.TimeoutSeconds = timeout
		if _, err = s.Save(ctx, ServiceInput{Service: invalid}); err != ErrInvalid {
			t.Fatal("invalid timeout accepted", timeout, err)
		}
	}
	personal := testService(t, s, "personal")
	secret := "alice"
	if err = s.Connect(ctx, owner, personal.ID, ConnectionInput{Version: personal.Version, Enabled: true, Credential: &secret}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Test(ctx, personal.ID, personal.Version); err != nil {
		t.Fatal(err)
	}
	personal, _, err = s.AdminDetails(ctx, personal.ID)
	if err != nil || personal.LastCheckStatus != "connected" {
		t.Fatal("personal authenticated without credential", err)
	}
	personal, err = s.SetPolicies(ctx, personal.ID, personal.Version, []ToolPolicy{{Name: "*", Allowed: false, Risk: "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	if tools, err := s.Tools(ctx, owner, personal.ID, false); err != nil || len(tools) != 0 {
		t.Fatal("restricted default did not deny", err, tools)
	}
	personal, err = s.SetPolicies(ctx, personal.ID, personal.Version, []ToolPolicy{{Name: "*", Allowed: false, Risk: "unknown"}, {Name: "echo", Allowed: true, Risk: "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	if tools, err := s.Tools(ctx, owner, personal.ID, false); err != nil || len(tools) != 1 || tools[0].Risk != "unknown" {
		t.Fatal("explicit personal allow did not override default", err, tools)
	}
	personal, err = s.SetPolicies(ctx, personal.ID, personal.Version, []ToolPolicy{{Name: "echo", Allowed: false, Risk: "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	if tools, err := s.Tools(ctx, owner, personal.ID, false); err != nil || len(tools) != 0 {
		t.Fatal("personal deny did not apply", err)
	}
}

func TestPerServiceExecutionDeadline(t *testing.T) {
	s, remote, owner, _, _ := testStore(t)
	ctx := context.Background()
	r := testService(t, s, "personal")
	r.TimeoutSeconds = 5
	r, err := s.Save(ctx, ServiceInput{Service: r})
	if err != nil {
		t.Fatal(err)
	}
	secret := "alice"
	if err = s.Connect(ctx, owner, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &secret}); err != nil {
		t.Fatal(err)
	}
	tools, err := s.Tools(ctx, owner, r.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	remote.wait = true
	start := time.Now()
	receipt, err := s.Call(ctx, owner, CallInput{ID: bson.NewObjectId().Hex(), ServiceID: r.ID, Tool: "echo", Revision: tools[0].Revision, Arguments: json.RawMessage(`{"text":"wait"}`)}, noLimit, testIdentity)
	if err != nil || receipt.Status != "unknown" || receipt.Error != "mcpTimeout" || time.Since(start) > 7*time.Second {
		t.Fatal("service timeout not enforced", err, receipt, time.Since(start))
	}
	var deadline time.Time
	if err = s.DB.QueryRow(`SELECT execution_deadline FROM mcp_call_receipts WHERE user_id=$1 AND id=$2`, owner, receipt.ID).Scan(&deadline); err != nil || deadline.Sub(start) > 6*time.Second {
		t.Fatal("receipt deadline ignored service budget", err)
	}
}

func TestAdmissionAndRevocationFailClosed(t *testing.T) {
	for _, reason := range []string{"admission", "identity", "service", "connection", "credential", "policy", "delete", "account"} {
		t.Run(reason, func(t *testing.T) {
			s, remote, owner, _, _ := testStore(t)
			ctx := context.Background()
			r := testService(t, s, "personal")
			secret := "alice"
			if err := s.Connect(ctx, owner, r.ID, ConnectionInput{Version: r.Version, Enabled: true, Credential: &secret}); err != nil {
				t.Fatal(err)
			}
			tools, err := s.Tools(ctx, owner, r.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			in := CallInput{ID: bson.NewObjectId().Hex(), ServiceID: r.ID, Tool: "echo", Revision: tools[0].Revision, Arguments: json.RawMessage(`{"text":"fixture"}`)}
			if reason == "admission" {
				_, err := s.Call(ctx, owner, in, func(context.Context, string, string, string) (func(), error) { return nil, ErrUnavailable }, testIdentity)
				if err != ErrUnavailable || remote.calls.Load() != 0 {
					t.Fatal("failed admission dispatched business call", err)
				}
				return
			}
			var authorized atomic.Bool
			authorized.Store(true)
			identity := func(context.Context) (bool, error) { return authorized.Load(), nil }
			remote.wait = true
			remote.started = make(chan struct{})
			done := make(chan error, 1)
			go func() { _, err := s.Call(ctx, owner, in, noLimit, identity); done <- err }()
			select {
			case <-remote.started:
			case <-time.After(5 * time.Second):
				t.Fatal("call never started")
			}
			switch reason {
			case "identity":
				authorized.Store(false)
			case "service":
				r.Enabled = false
				_, err = s.Save(ctx, ServiceInput{Service: r})
			case "connection":
				err = s.Connect(ctx, owner, r.ID, ConnectionInput{Version: r.Version, Enabled: false})
			case "credential":
				err = s.ClearCredential(ctx, owner, r.ID)
			case "policy":
				_, err = s.SetPolicies(ctx, r.ID, r.Version, []ToolPolicy{{Name: "echo", Allowed: false, Risk: "unknown"}})
			case "delete":
				err = s.Delete(ctx, r.ID, r.Version)
			case "account":
				_, err = s.DB.Exec(`UPDATE users SET flag='D' WHERE id=$1`, owner)
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil && !(reason == "account" && err == ErrNotFound) {
					t.Fatal("revoked call returned unexpected error", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("revocation did not stop wait")
			}
			var status string
			if err = s.DB.QueryRow(`SELECT status FROM mcp_call_receipts WHERE user_id=$1 AND id=$2`, owner, in.ID).Scan(&status); err != nil || status != "unknown" {
				t.Fatal("revoked call not marked unknown", status, err)
			}
			if remote.calls.Load() != 1 {
				t.Fatal("business call replayed")
			}
			if reason == "identity" {
				if _, err = s.Call(ctx, owner, in, noLimit, identity); err != ErrDenied {
					t.Fatal("revoked identity retrieved old result", err)
				}
			}
			if reason == "account" {
				if _, err = s.Receipt(ctx, owner, in.ID); err != ErrNotFound {
					t.Fatal("disabled account retrieved result", err)
				}
			}
		})
	}
}

func TestSelectedServiceLimitSurvivesGlobalToggle(t *testing.T) {
	s, _, owner, _, _ := testStore(t)
	ctx := context.Background()
	definitions := make([]Service, 0, 20)
	for i := 0; i < 20; i++ {
		r, err := saveTestedService(ctx, s, ServiceInput{Service: Service{Name: "fixture", Mode: "public", Endpoint: "https://mcp.example/mcp", Auth: "none", Enabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Connect(ctx, owner, r.ID, ConnectionInput{Version: r.Version, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		r.Enabled = false
		r, err = s.Save(ctx, ServiceInput{Service: r})
		if err != nil {
			t.Fatal(err)
		}
		definitions = append(definitions, r)
	}
	extra, err := saveTestedService(ctx, s, ServiceInput{Service: Service{Name: "extra", Mode: "public", Endpoint: "https://mcp.example/mcp", Auth: "none", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Connect(ctx, owner, extra.ID, ConnectionInput{Version: extra.Version, Enabled: true}); err != ErrLimit {
		t.Fatal("global disable freed preferences and allowed unbounded resurrection", err)
	}
	list, err := s.List(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	selected := 0
	for _, c := range list {
		if c.Selected {
			selected++
			if c.Enabled {
				t.Fatal("globally disabled service remained effective")
			}
		}
	}
	if selected != 20 {
		t.Fatal("saved preferences lost", selected)
	}
	if err = s.Connect(ctx, owner, definitions[0].ID, ConnectionInput{Version: definitions[0].Version, Enabled: false}); err != nil {
		t.Fatal("could not stop a globally disabled preference", err)
	}
	if err = s.Connect(ctx, owner, extra.ID, ConnectionInput{Version: extra.Version, Enabled: true}); err != nil {
		t.Fatal("explicit disable did not free slot", err)
	}
	for _, r := range definitions {
		r.Enabled = true
		if _, err = s.Save(ctx, ServiceInput{Service: r}); err != nil {
			t.Fatal(err)
		}
	}
	list, err = s.List(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	enabled := 0
	for _, c := range list {
		if c.Enabled {
			enabled++
		}
	}
	if enabled != 20 {
		t.Fatal("global re-enable violated selected service limit", enabled)
	}
}

func saveTestedService(ctx context.Context, s Store, in ServiceInput) (Service, error) {
	_, proof, err := s.Preview(ctx, in, "temporary-test-credential")
	if err != nil {
		return Service{}, err
	}
	in.TestToken = proof
	return s.Save(ctx, in)
}
