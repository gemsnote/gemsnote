package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/internal/ai"
	"gopkg.in/mgo.v2/bson"
)

type Store struct {
	DB            *sql.DB
	Keys          ai.Keyring
	Remote        Remote
	ClientVersion string
}

func (s Store) remote() Remote {
	if s.Remote != nil {
		return s.Remote
	}
	return HTTPRemote{Version: s.ClientVersion}
}

type serviceRow struct {
	Service
	secret  string
	catalog []Tool
}
type scanner interface{ Scan(...any) error }

const serviceColumns = `id,name,description,mode,endpoint,auth,header,credential_label,credential_help,enabled,version,auth_version,credential_version,policy_version,credential,catalog,timeout_seconds,concurrency,daily_calls,last_check_status,last_checked_at`

func scanService(row scanner) (serviceRow, error) {
	var r serviceRow
	var raw []byte
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Mode, &r.Endpoint, &r.Auth, &r.Header, &r.CredentialLabel, &r.CredentialHelp, &r.Enabled, &r.Version, &r.AuthVersion, &r.CredentialVersion, &r.PolicyVersion, &r.secret, &raw, &r.TimeoutSeconds, &r.Concurrency, &r.DailyCalls, &r.LastCheckStatus, &r.LastCheckedAt)
	if err == sql.ErrNoRows {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(raw, &r.catalog); err != nil {
		return r, err
	}
	r.Configured = r.Auth == "none" || r.secret != ""
	return r, nil
}
func (s Store) get(ctx context.Context, id string) (serviceRow, error) {
	if !validID(id) {
		return serviceRow{}, ErrInvalid
	}
	return scanService(s.DB.QueryRowContext(ctx, `SELECT `+serviceColumns+` FROM mcp_services WHERE id=$1`, id))
}
func (s Store) ListAdmin(ctx context.Context) ([]Service, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+serviceColumns+` FROM mcp_services ORDER BY lower(name),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Service, 0)
	for rows.Next() {
		r, e := scanService(rows)
		if e != nil {
			return nil, e
		}
		result = append(result, r.Service)
	}
	return result, rows.Err()
}

func binding(r serviceRow, owner string, credentialVersion int64) string {
	kind := "personal"
	if r.Mode == "public" {
		kind = "public"
		owner = ""
		credentialVersion = r.CredentialVersion
	}
	return scope(kind, owner, r.ID, strconv.FormatInt(r.AuthVersion, 10)+":"+strconv.FormatInt(credentialVersion, 10))
}

func (s Store) Save(ctx context.Context, in ServiceInput) (Service, error) {
	if err := validateService(in); err != nil {
		return Service{}, err
	}
	if err := validateEndpoint(in.Endpoint); err != nil {
		return Service{}, err
	}
	var preview []Tool
	if in.TestToken != "" {
		var err error
		preview, err = s.checkedPreview(ctx, in)
		if err != nil {
			return Service{}, err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	var r serviceRow
	create := in.ID == ""
	if create {
		if in.Version != 0 {
			return Service{}, ErrInvalid
		}
		r.Service = Service{ID: bson.NewObjectId().Hex(), Version: 1, AuthVersion: 1, CredentialVersion: 1, PolicyVersion: 1, LastCheckStatus: "unchecked"}
	} else {
		if !validID(in.ID) {
			return Service{}, ErrInvalid
		}
		r, err = scanService(tx.QueryRowContext(ctx, `SELECT `+serviceColumns+` FROM mcp_services WHERE id=$1 FOR UPDATE`, in.ID))
		if err != nil {
			return Service{}, err
		}
		if in.Version != r.Version {
			return Service{}, ErrConflict
		}
		if in.Mode != r.Mode || in.Endpoint != r.Endpoint || in.Auth != r.Auth || in.Header != r.Header {
			r.AuthVersion++
			r.secret = ""
			r.catalog = nil
			r.LastCheckStatus = "unchecked"
			r.LastCheckedAt = nil
		}
		r.Version++
	}
	r.Name = strings.TrimSpace(in.Name)
	r.Description = in.Description
	r.Mode = in.Mode
	r.Endpoint = in.Endpoint
	r.Auth = in.Auth
	r.Header = in.Header
	r.CredentialLabel = in.CredentialLabel
	r.CredentialHelp = in.CredentialHelp
	r.Enabled = in.Enabled
	r.TimeoutSeconds = in.TimeoutSeconds
	r.Concurrency = in.Concurrency
	r.DailyCalls = in.DailyCalls
	if in.Credential != nil {
		r.CredentialVersion++
		r.secret, err = seal(s.Keys, binding(r, "", r.CredentialVersion), []byte(*in.Credential), MaxCredentialBytes)
		if err != nil {
			return Service{}, err
		}
		r.catalog = nil
		r.LastCheckStatus = "unchecked"
		r.LastCheckedAt = nil
	}
	if in.ClearCredential || r.Auth == "none" || r.Mode == "personal" {
		if r.secret != "" {
			r.CredentialVersion++
			r.catalog = nil
			r.LastCheckStatus = "unchecked"
			r.LastCheckedAt = nil
		}
		r.secret = ""
	}
	if in.TestToken != "" {
		r.catalog = preview
		for i := range r.catalog {
			r.catalog[i].ServiceID = r.ID
			r.catalog[i].ServiceName = r.Name
			r.catalog[i].Identity = r.Mode
		}
		now := time.Now()
		r.LastCheckStatus = "connected"
		r.LastCheckedAt = &now
	}
	if r.Enabled && r.LastCheckStatus != "connected" {
		return Service{}, ErrTestRequired
	}
	r.Configured = r.Auth == "none" || r.secret != ""
	if r.Mode == "public" && r.Enabled && !r.Configured {
		return Service{}, ErrCredentials
	}
	if r.catalog == nil {
		r.catalog = []Tool{}
	}
	raw, _ := json.Marshal(r.catalog)
	if create {
		_, err = tx.ExecContext(ctx, `INSERT INTO mcp_services (`+serviceColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`, r.ID, r.Name, r.Description, r.Mode, r.Endpoint, r.Auth, r.Header, r.CredentialLabel, r.CredentialHelp, r.Enabled, r.Version, r.AuthVersion, r.CredentialVersion, r.PolicyVersion, r.secret, string(raw), r.TimeoutSeconds, r.Concurrency, r.DailyCalls, r.LastCheckStatus, r.LastCheckedAt)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE mcp_services SET name=$2,description=$3,mode=$4,endpoint=$5,auth=$6,header=$7,credential_label=$8,credential_help=$9,enabled=$10,version=$11,auth_version=$12,credential_version=$13,policy_version=$14,credential=$15,catalog=$16,timeout_seconds=$17,concurrency=$18,daily_calls=$19,last_check_status=$20,last_checked_at=$21 WHERE id=$1`, r.ID, r.Name, r.Description, r.Mode, r.Endpoint, r.Auth, r.Header, r.CredentialLabel, r.CredentialHelp, r.Enabled, r.Version, r.AuthVersion, r.CredentialVersion, r.PolicyVersion, r.secret, string(raw), r.TimeoutSeconds, r.Concurrency, r.DailyCalls, r.LastCheckStatus, r.LastCheckedAt)
	}
	if err != nil {
		return Service{}, err
	}
	if err = tx.Commit(); err != nil {
		return Service{}, err
	}
	return r.Service, nil
}

func (s Store) Delete(ctx context.Context, id string, version int64) error {
	if !validID(id) || version < 1 {
		return ErrInvalid
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM mcp_services WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s Store) Test(ctx context.Context, id string, version int64) ([]Tool, error) {
	r, err := s.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Version != version {
		return nil, ErrConflict
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout())
	defer cancel()
	if err = validateEndpoint(r.Endpoint); err != nil {
		return nil, err
	}
	if r.Mode == "personal" {
		if r.LastCheckStatus == "connected" {
			return nil, nil
		}
		return nil, s.recordCheck(ctx, r, "configuration-valid")
	} // Configuration checked; user authentication not claimed.
	secret := ""
	if r.Auth != "none" {
		p, e := unseal(s.Keys, binding(r, "", r.CredentialVersion), r.secret, MaxCredentialBytes)
		if e != nil {
			s.recordCheck(ctx, r, "unavailable")
			return nil, e
		}
		secret = string(p)
	}
	tools, err := s.remote().Discover(ctx, r.Service, secret)
	if err != nil {
		s.recordCheck(ctx, r, "unavailable")
		return nil, err
	}
	raw, _ := json.Marshal(tools)
	res, err := s.DB.ExecContext(ctx, `UPDATE mcp_services SET catalog=$3,last_check_status='connected',last_checked_at=now() WHERE id=$1 AND version=$2`, id, version, string(raw))
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, ErrConflict
	}
	return tools, nil
}

func (s Store) recordCheck(ctx context.Context, r serviceRow, status string) error {
	// Timeouts/cancellation must still leave an honest, bounded check status.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	res, err := s.DB.ExecContext(cleanup, `UPDATE mcp_services SET last_check_status=$3,last_checked_at=now(),enabled=CASE WHEN $3='connected' THEN enabled ELSE false END WHERE id=$1 AND version=$2`, r.ID, r.Version, status)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s Store) Policies(ctx context.Context, id string) ([]ToolPolicy, error) {
	if !validID(id) {
		return nil, ErrInvalid
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT name,allowed,risk,schema_digest FROM mcp_tool_policies WHERE service_id=$1 ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	p := make([]ToolPolicy, 0)
	for rows.Next() {
		var t ToolPolicy
		if err = rows.Scan(&t.Name, &t.Allowed, &t.Risk, &t.SchemaDigest); err != nil {
			return nil, err
		}
		p = append(p, t)
	}
	return p, rows.Err()
}
func (s Store) SetPolicies(ctx context.Context, id string, version int64, policies []ToolPolicy) (Service, error) {
	if !validID(id) || len(policies) > MaxTools {
		return Service{}, ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	r, err := scanService(tx.QueryRowContext(ctx, `SELECT `+serviceColumns+` FROM mcp_services WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return Service{}, err
	}
	if r.Version != version {
		return Service{}, ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM mcp_tool_policies WHERE service_id=$1`, id); err != nil {
		return Service{}, err
	}
	seen := map[string]bool{}
	for _, p := range policies {
		if p.Name == "" || len(p.Name) > 128 || seen[p.Name] || p.Risk != "read" && p.Risk != "write" && p.Risk != "unknown" {
			return Service{}, ErrInvalid
		}
		seen[p.Name] = true
		if p.Name == "*" && (r.Mode != "personal" || p.Allowed || p.Risk != "unknown" || p.SchemaDigest != "") {
			return Service{}, ErrInvalid
		}
		if p.Allowed && (r.Mode == "public" || p.Risk != "unknown") {
			// A read classification is trusted only for the exact schema reviewed.
			valid := false
			for _, t := range r.catalog {
				if t.Name == p.Name && t.SchemaDigest == p.SchemaDigest {
					valid = true
					break
				}
			}
			if !valid {
				return Service{}, ErrConflict
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO mcp_tool_policies(service_id,name,allowed,risk,schema_digest) VALUES($1,$2,$3,$4,$5)`, id, p.Name, p.Allowed, p.Risk, p.SchemaDigest)
		if err != nil {
			return Service{}, err
		}
	}
	r.Version++
	r.PolicyVersion++
	_, err = tx.ExecContext(ctx, `UPDATE mcp_services SET version=$2,policy_version=$3 WHERE id=$1`, id, r.Version, r.PolicyVersion)
	if err != nil {
		return Service{}, err
	}
	if err = tx.Commit(); err != nil {
		return Service{}, err
	}
	return r.Service, nil
}

func (s Store) List(ctx context.Context, owner string) ([]Connection, error) {
	if !validID(owner) {
		return nil, ErrInvalid
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id,s.name,s.description,s.mode,s.auth,s.credential_label,s.credential_help,s.enabled,s.version,s.auth_version,s.credential_version,s.policy_version,s.credential<>'',COALESCE(u.enabled,false),COALESCE(u.credential<>'',false),COALESCE(u.auth_version,0),s.timeout_seconds,s.concurrency,s.daily_calls,s.last_check_status,s.last_checked_at FROM mcp_services s LEFT JOIN mcp_user_services u ON u.service_id=s.id AND u.user_id=$1 ORDER BY lower(s.name),s.id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Connection, 0)
	for rows.Next() {
		var c Connection
		var public bool
		var authVersion int64
		err = rows.Scan(&c.Service.ID, &c.Service.Name, &c.Service.Description, &c.Service.Mode, &c.Service.Auth, &c.Service.CredentialLabel, &c.Service.CredentialHelp, &c.Service.Enabled, &c.Service.Version, &c.Service.AuthVersion, &c.Service.CredentialVersion, &c.Service.PolicyVersion, &public, &c.Enabled, &c.HasCredential, &authVersion, &c.Service.TimeoutSeconds, &c.Service.Concurrency, &c.Service.DailyCalls, &c.Service.LastCheckStatus, &c.Service.LastCheckedAt)
		if err != nil {
			return nil, err
		}
		c.Service.Configured = c.Service.Mode == "public" && (c.Service.Auth == "none" || public)
		c.Selected = c.Enabled
		c.Enabled = c.Enabled && c.Service.Enabled && authVersion == c.Service.AuthVersion
		c.NeedsCredential = c.Service.Mode == "personal" && (!c.HasCredential || authVersion != c.Service.AuthVersion)
		result = append(result, c)
	}
	return result, rows.Err()
}

func revision(r serviceRow, owner string, userRevision int64, t Tool) string {
	return digest([]byte(fmt.Sprintf("%s/%s/%d/%d/%d/%d/%d/%s/%s", owner, r.ID, r.Version, r.AuthVersion, r.CredentialVersion, r.PolicyVersion, userRevision, t.Name, t.SchemaDigest)))
}

func (s Store) Connect(ctx context.Context, owner, id string, in ConnectionInput) error {
	if !validID(owner) {
		return ErrInvalid
	}
	r, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if r.Version != in.Version {
		return ErrConflict
	}
	if in.Credential != nil && (!in.Enabled || !validSecret(*in.Credential) || r.Mode != "personal") {
		return ErrInvalid
	}
	if in.Enabled && !r.Enabled {
		return ErrDenied
	}
	var encrypted string
	var authVersion, credentialVersion int64
	err = s.DB.QueryRowContext(ctx, `SELECT credential,auth_version,credential_version FROM mcp_user_services WHERE user_id=$1 AND service_id=$2`, owner, id).Scan(&encrypted, &authVersion, &credentialVersion)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	oldVersion := credentialVersion
	if authVersion != r.AuthVersion {
		encrypted = ""
	}
	tools := []Tool{}
	if in.Enabled && r.Mode == "personal" {
		secret := ""
		if in.Credential != nil {
			secret = *in.Credential
			credentialVersion++
			encrypted, err = seal(s.Keys, binding(r, owner, credentialVersion), []byte(secret), MaxCredentialBytes)
			if err != nil {
				return err
			}
		} else {
			plain, e := unseal(s.Keys, binding(r, owner, credentialVersion), encrypted, MaxCredentialBytes)
			if e != nil {
				return e
			}
			secret = string(plain)
		}
		tools, err = s.remote().Discover(ctx, r.Service, secret)
		if err != nil {
			return err
		}
	}
	if in.Enabled && r.Mode == "public" && !r.Configured {
		return ErrCredentials
	}
	raw, _ := json.Marshal(tools)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize with configuration/policy changes after the potentially slow
	// credential test. Failed validation never overwrites the previous binding.
	var current int64
	err = tx.QueryRowContext(ctx, `SELECT version FROM mcp_services WHERE id=$1 FOR SHARE`, id).Scan(&current)
	if err != nil {
		return err
	}
	if current != r.Version {
		return ErrConflict
	}
	var flag string
	if err = tx.QueryRowContext(ctx, `SELECT flag FROM users WHERE id=$1 FOR UPDATE`, owner).Scan(&flag); err != nil {
		return err
	}
	if flag != "A" {
		return ErrDenied
	}
	if in.Enabled {
		var enabledCount int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM mcp_user_services WHERE user_id=$1 AND service_id<>$2 AND enabled`, owner, id).Scan(&enabledCount); err != nil {
			return err
		}
		if enabledCount >= 20 {
			return ErrLimit
		}
	}
	if credentialVersion == 0 {
		credentialVersion = 1
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO mcp_user_services(user_id,service_id,enabled,credential,auth_version,credential_version,catalog) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(user_id,service_id) DO UPDATE SET enabled=EXCLUDED.enabled,credential=EXCLUDED.credential,auth_version=EXCLUDED.auth_version,credential_version=EXCLUDED.credential_version,catalog=CASE WHEN $3 THEN EXCLUDED.catalog ELSE mcp_user_services.catalog END WHERE mcp_user_services.credential_version=$8`, owner, id, in.Enabled, encrypted, r.AuthVersion, credentialVersion, string(raw), oldVersion)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func (s Store) ClearCredential(ctx context.Context, owner, id string) error {
	if !validID(owner) || !validID(id) {
		return ErrInvalid
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE mcp_user_services u SET enabled=false,credential='',catalog='[]',credential_version=u.credential_version+1 FROM mcp_services s WHERE u.service_id=s.id AND s.mode='personal' AND u.user_id=$1 AND u.service_id=$2`, owner, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

type access struct {
	row          serviceRow
	secret       string
	userRevision int64
	tools        []Tool
}

func (s Store) access(ctx context.Context, owner, id string) (access, error) {
	a := access{}
	if !validID(owner) {
		return a, ErrInvalid
	}
	r, err := s.get(ctx, id)
	if err != nil {
		return a, err
	}
	a.row = r
	var encrypted string
	var raw []byte
	var authVersion int64
	var enabled, available bool
	err = s.DB.QueryRowContext(ctx, `SELECT u.enabled,u.credential,u.auth_version,u.credential_version,u.catalog,a.flag='A' FROM mcp_user_services u JOIN users a ON a.id=u.user_id WHERE u.user_id=$1 AND u.service_id=$2`, owner, id).Scan(&enabled, &encrypted, &authVersion, &a.userRevision, &raw, &available)
	if err == sql.ErrNoRows {
		return a, ErrDenied
	}
	if err != nil {
		return a, err
	}
	if !available || !enabled || !r.Enabled || authVersion != r.AuthVersion {
		return a, ErrDenied
	}
	if r.Mode == "public" {
		encrypted = r.secret
		a.tools = r.catalog
	} else {
		if err = json.Unmarshal(raw, &a.tools); err != nil {
			return a, err
		}
	}
	if r.Auth != "none" {
		plain, e := unseal(s.Keys, binding(r, owner, a.userRevision), encrypted, MaxCredentialBytes)
		if e != nil {
			return a, e
		}
		a.secret = string(plain)
	}
	return a, nil
}

func (s Store) Tools(ctx context.Context, owner, id string, refresh bool) ([]Tool, error) {
	a, err := s.access(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	if refresh {
		a.tools, err = s.remote().Discover(ctx, a.row.Service, a.secret)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(a.tools)
		if a.row.Mode == "personal" {
			_, err = s.DB.ExecContext(ctx, `UPDATE mcp_user_services SET catalog=$5 WHERE user_id=$1 AND service_id=$2 AND auth_version=$3 AND credential_version=$4`, owner, id, a.row.AuthVersion, a.userRevision, string(raw))
		} else {
			// Public approval never follows a changed remote schema implicitly.
			_, err = s.DB.ExecContext(ctx, `UPDATE mcp_services SET catalog=$3 WHERE id=$1 AND version=$2`, id, a.row.Version, string(raw))
		}
		if err != nil {
			return nil, err
		}
	}
	policies, err := s.Policies(ctx, id)
	if err != nil {
		return nil, err
	}
	rules := map[string]ToolPolicy{}
	for _, p := range policies {
		rules[p.Name] = p
	}
	result := make([]Tool, 0)
	for _, t := range a.tools {
		p, exists := rules[t.Name]
		if !exists && a.row.Mode == "personal" {
			p, exists = rules["*"]
		}
		if a.row.Mode == "public" && (!exists || !p.Allowed || p.SchemaDigest != t.SchemaDigest) {
			continue
		}
		if exists && !p.Allowed {
			continue
		}
		t.Risk = "unknown"
		if exists && p.SchemaDigest == t.SchemaDigest {
			t.Risk = p.Risk
		}
		t.ServiceID = id
		t.ServiceName = a.row.Name
		t.Identity = a.row.Mode
		t.Revision = revision(a.row, owner, a.userRevision, t)
		result = append(result, t)
	}
	return result, nil
}
