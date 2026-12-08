package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Admission is backed by shared Redis in the application. Requiring it here
// makes a missing/failed limiter fail closed rather than execute unbounded.
type Admission func(ctx context.Context, owner, service, id string) (release func(), err error)
type Identity func(context.Context) (bool, error)
type dispatchCheckKey struct{}

func canonicalCall(in CallInput) (CallInput, string, error) {
	if !validID(in.ID) || !validID(in.ServiceID) || in.Tool == "" || len(in.Tool) > 128 || len(in.Revision) != 64 || len(in.Arguments) > 64<<10 {
		return in, "", ErrInvalid
	}
	object, err := decodeObject(in.Arguments)
	if err != nil {
		return in, "", ErrInvalid
	}
	in.Arguments, _ = json.Marshal(object)
	raw, _ := json.Marshal(in)
	return in, digest(raw), nil
}

func (s Store) Receipt(ctx context.Context, owner, id string) (Receipt, error) {
	r, _, err := s.receipt(ctx, owner, id)
	return r, err
}

func (s Store) receipt(ctx context.Context, owner, id string) (Receipt, string, error) {
	var r Receipt
	var encrypted, hash string
	var expires, deadline time.Time
	if !validID(owner) || !validID(id) {
		return r, "", ErrInvalid
	}
	err := s.DB.QueryRowContext(ctx, `SELECT r.id,r.service_id,r.tool,r.status,r.error,r.created_at,r.expires_at,r.result,r.digest,r.execution_deadline FROM mcp_call_receipts r JOIN users u ON u.id=r.user_id AND u.flag='A' WHERE r.user_id=$1 AND r.id=$2`, owner, id).Scan(&r.ID, &r.ServiceID, &r.Tool, &r.Status, &r.Error, &r.CreatedAt, &expires, &encrypted, &hash, &deadline)
	if err == sql.ErrNoRows {
		return r, "", ErrNotFound
	}
	if err != nil {
		return r, "", err
	}
	if r.Status == "running" && time.Now().After(deadline.Add(10*time.Second)) {
		r.Status = "unknown"
		r.Error = "mcpResultUnknown"
	}
	if encrypted != "" && time.Now().Before(expires) {
		plain, e := unseal(s.Keys, scope("result", owner, id, "1"), encrypted, MaxResponseBytes)
		if e != nil {
			return r, "", e
		}
		var result Result
		if json.Unmarshal(plain, &result) != nil {
			return r, "", ErrRemote
		}
		r.Result = &result
	}
	return r, hash, nil
}

func (s Store) Cancel(ctx context.Context, owner, id string) error {
	if !validID(owner) || !validID(id) {
		return ErrInvalid
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE mcp_call_receipts SET cancel_requested=true WHERE user_id=$1 AND id=$2`, owner, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s Store) Call(ctx context.Context, owner string, in CallInput, reserve Admission, identity Identity) (Receipt, error) {
	in, hash, err := canonicalCall(in)
	if err != nil || !validID(owner) {
		return Receipt{}, ErrInvalid
	}
	if identity == nil || reserve == nil {
		return Receipt{}, ErrUnavailable
	}
	if ok, e := identity(ctx); e != nil || !ok {
		return Receipt{}, ErrDenied
	}
	if old, oldHash, e := s.receipt(ctx, owner, in.ID); e == nil {
		if hash != oldHash {
			return Receipt{}, ErrConflict
		}
		return old, nil
	} else if e != ErrNotFound {
		return Receipt{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	if identity == nil || reserve == nil {
		return Receipt{}, ErrUnavailable
	}
	if ok, e := identity(ctx); e != nil || !ok {
		return Receipt{}, ErrDenied
	}
	tools, err := s.Tools(ctx, owner, in.ServiceID, false)
	if err != nil {
		return Receipt{}, err
	}
	var tool Tool
	found := false
	for _, t := range tools {
		if t.Name == in.Tool {
			tool = t
			found = true
			break
		}
	}
	if !found {
		return Receipt{}, ErrDenied
	}
	if tool.Revision != in.Revision {
		return Receipt{}, ErrConflict
	}
	if err = validateArguments(tool.InputSchema, in.Arguments); err != nil {
		return Receipt{}, err
	}
	a, err := s.access(ctx, owner, in.ServiceID)
	if err != nil {
		return Receipt{}, err
	}
	if revision(a.row, owner, a.userRevision, tool) != in.Revision {
		return Receipt{}, ErrConflict
	}
	ctx, serviceCancel := context.WithTimeout(ctx, a.row.Timeout())
	defer serviceCancel()
	release, err := reserve(ctx, owner, in.ServiceID, in.ID)
	if err != nil {
		return Receipt{}, err
	}
	defer release()
	// Insert before dispatch. A crash leaves an unknown receipt, never an
	// invitation to replay a paid/destructive call after a timeout.
	deadline, _ := ctx.Deadline()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO mcp_call_receipts(user_id,id,service_id,tool,digest,status,expires_at,execution_deadline) VALUES($1,$2,$3,$4,$5,'running',now()+interval '15 minutes',$6) ON CONFLICT DO NOTHING`, owner, in.ID, in.ServiceID, in.Tool, hash, deadline)
	if err != nil {
		return Receipt{}, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		old, h, e := s.receipt(ctx, owner, in.ID)
		if e != nil {
			return old, e
		}
		if h != hash {
			return old, ErrConflict
		}
		return old, nil
	}
	// Recheck immediately before dispatch, including after an HTTP MCP peer's
	// tool discovery. The polling watcher is cancellation assistance, not the
	// only authorization boundary around a potentially slow handshake.
	dispatchCheck := func(check context.Context) error {
		if ok, e := identity(check); e != nil || !ok {
			return ErrDenied
		}
		latest, e := s.Tools(check, owner, in.ServiceID, false)
		if e != nil {
			return e
		}
		allowed := false
		for _, t := range latest {
			if t.Name == in.Tool && t.Revision == in.Revision {
				allowed = true
				break
			}
		}
		if !allowed {
			return ErrConflict
		}
		var cancelled bool
		if e = s.DB.QueryRowContext(check, `SELECT cancel_requested FROM mcp_call_receipts WHERE user_id=$1 AND id=$2`, owner, in.ID).Scan(&cancelled); e != nil {
			return e
		}
		if cancelled {
			return context.Canceled
		}
		return nil
	}
	// Cancellation/revocation is observed across web instances through the
	// database. No MCP protocol session or cancel handle is shared by users.
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				var revoked bool
				err := s.DB.QueryRowContext(ctx, `SELECT r.cancel_requested OR NOT s.enabled OR NOT u.enabled OR a.flag<>'A' OR s.version<>$4 OR s.auth_version<>u.auth_version OR u.credential_version<>$5 FROM mcp_call_receipts r LEFT JOIN mcp_services s ON s.id=r.service_id LEFT JOIN mcp_user_services u ON u.service_id=s.id AND u.user_id=r.user_id JOIN users a ON a.id=r.user_id WHERE r.user_id=$1 AND r.id=$2 AND r.service_id=$3`, owner, in.ID, in.ServiceID, a.row.Version, a.userRevision).Scan(&revoked)
				ok, e := identity(ctx)
				if err != nil || revoked || e != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	var result Result
	callErr := dispatchCheck(ctx)
	if callErr == nil {
		result, callErr = s.remote().Call(context.WithValue(ctx, dispatchCheckKey{}, dispatchCheck), a.row.Service, a.secret, tool, in.Arguments)
	}
	close(done)
	<-watchDone
	// Request cancellation must not prevent recording an already executed
	// result. Keep the cleanup bounded and independent of the browser context.
	finish, finishCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finishCancel()
	status := "completed"
	code := ""
	encrypted := ""
	if callErr != nil {
		status = "unknown"
		code = "mcpResultUnknown"
		if errors.Is(callErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			code = "mcpTimeout"
		}
	} else {
		raw, e := json.Marshal(result)
		if e == nil {
			encrypted, e = seal(s.Keys, scope("result", owner, in.ID, "1"), raw, MaxResponseBytes)
		}
		if e != nil {
			status = "unknown"
			code = "mcpResultUnknown"
		}
	}
	_, err = s.DB.ExecContext(finish, `UPDATE mcp_call_receipts SET status=$3,error=$4,result=$5 WHERE user_id=$1 AND id=$2`, owner, in.ID, status, code, encrypted)
	if err != nil {
		return Receipt{}, ErrUnavailable
	}
	return s.Receipt(finish, owner, in.ID)
}

// Cleanup removes result ciphertext after its recovery window and bounded
// audit metadata after 30 days. Called by the existing worker retention loop.
func (s Store) Cleanup(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE mcp_call_receipts SET result='' WHERE expires_at<now() AND result<>''; DELETE FROM mcp_call_receipts WHERE created_at<now()-interval '30 days'`)
	return err
}
