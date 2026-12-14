package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"time"
	"unicode/utf8"

	"github.com/gemsnote/gemsnote/app/info"
	"github.com/gemsnote/gemsnote/app/service"
	"github.com/gemsnote/gemsnote/internal/mcp"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

func (c Api2) mcpBody(value interface{}) error {
	contentType, _, err := mime.ParseMediaType(c.Request.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return mcp.ErrInvalid
	}
	raw := c.Params.JSON
	if len(raw) == 0 {
		reader := c.Request.GetBody()
		if reader == nil {
			return mcp.ErrInvalid
		}
		raw, err = io.ReadAll(io.LimitReader(reader, mcp.MaxResponseBytes+1))
		if err != nil {
			return mcp.ErrInvalid
		}
	}
	if len(raw) > mcp.MaxResponseBytes {
		return mcp.ErrLimit
	}
	if !utf8.Valid(raw) {
		return mcp.ErrInvalid
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return mcp.ErrInvalid
	}
	for _, field := range object {
		if bytes.Equal(bytes.TrimSpace(field), []byte("null")) {
			return mcp.ErrInvalid
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(interface{})) != io.EOF {
		return mcp.ErrInvalid
	}
	return nil
}

func (c Api2) mcpError(err error) revel.Result {
	c.Response.Status = 500
	msg := "mcpOperationFailed"
	switch {
	case errors.Is(err, mcp.ErrTestRequired):
		c.Response.Status = 409
		msg = err.Error()
	case errors.Is(err, mcp.ErrInvalid), errors.Is(err, mcp.ErrSchema):
		c.Response.Status = 400
		msg = err.Error()
	case errors.Is(err, mcp.ErrNotFound):
		c.Response.Status = 404
		msg = "mcpNotFound"
	case errors.Is(err, mcp.ErrConflict):
		c.Response.Status = 409
		msg = "mcpConfigurationChanged"
	case errors.Is(err, mcp.ErrCredentials):
		c.Response.Status = 409
		msg = "mcpCredentialsUnavailable"
	case errors.Is(err, mcp.ErrEndpoint):
		c.Response.Status = 403
		msg = err.Error()
	case errors.Is(err, mcp.ErrDenied):
		c.Response.Status = 403
		msg = "mcpToolNotAllowed"
	case errors.Is(err, mcp.ErrUnavailable):
		c.Response.Status = 503
		msg = "mcpUnavailable"
	case errors.Is(err, mcp.ErrLimit):
		c.Response.Status = 429
		msg = "mcpLimitExceeded"
	case errors.Is(err, mcp.ErrRegistry):
		c.Response.Status = 502
		msg = err.Error()
	case errors.Is(err, mcp.ErrRemote):
		c.Response.Status = 502
		msg = "mcpRemoteUnavailable"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		c.Response.Status = 504
		msg = "mcpTimeout"
	}
	return c.RenderJSON(info.Re{Ok: false, Msg: msg})
}

func (c Api2) mcpStore(admin bool) (mcp.Store, revel.Result) {
	c.Response.Out.Header().Set("Cache-Control", "no-store")
	if admin && !configService.IsAdmin(c.GetUserId()) {
		c.Response.Status = 403
		return mcp.Store{}, c.RenderJSON(info.Re{Ok: false, Msg: "noPermission"})
	}
	s, err := service.MCPStore()
	if err != nil {
		return s, c.mcpError(err)
	}
	return s, nil
}

func (c Api2) MCPAdminServices() revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	list, err := s.ListAdmin(c.Request.Context())
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Services": list})
}
func (c Api2) MCPCreateService() revel.Result          { return c.mcpSaveService("", true) }
func (c Api2) MCPUpdateService(id string) revel.Result { return c.mcpSaveService(id, false) }
func (c Api2) mcpSaveService(id string, create bool) revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	var in mcp.ServiceInput
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	if create {
		in.ID = ""
		in.Version = 0
	} else {
		in.ID = id
	}
	in.TestOwner = c.GetUserId()
	item, err := s.Save(c.Request.Context(), in)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Service": item})
}
func (c Api2) MCPDeleteService(id string) revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	var in struct {
		Version int64 `json:"version"`
	}
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	if err := s.Delete(c.Request.Context(), id, in.Version); err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}
func (c Api2) MCPTestService(id string) revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	var in struct {
		Version int64 `json:"version"`
	}
	if c.mcpBody(&in) != nil || !bson.IsObjectIdHex(id) {
		return c.mcpError(mcp.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mcp.DefaultTimeout)
	defer cancel()
	release, err := service.ReserveMCP(ctx, c.GetUserId(), id, bson.NewObjectId().Hex())
	if err != nil {
		return c.mcpError(err)
	}
	defer release()
	tools, err := s.Test(ctx, id, in.Version)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Authenticated": tools != nil, "Tools": tools})
}
func (c Api2) MCPServiceTools(id string) revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	item, tools, err := s.AdminDetails(c.Request.Context(), id)
	if err != nil {
		return c.mcpError(err)
	}
	policies, err := s.Policies(c.Request.Context(), id)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Service": item, "Tools": tools, "Policies": policies})
}
func (c Api2) MCPSetPolicies(id string) revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	var in struct {
		Version  int64            `json:"version"`
		Policies []mcp.ToolPolicy `json:"policies"`
	}
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	item, err := s.SetPolicies(c.Request.Context(), id, in.Version, in.Policies)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Service": item})
}
func (c Api2) MCPServices() revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	list, err := s.List(c.Request.Context(), c.GetUserId())
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Services": list})
}
func (c Api2) MCPConnect(id string) revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	var in mcp.ConnectionInput
	if c.mcpBody(&in) != nil || !bson.IsObjectIdHex(id) {
		return c.mcpError(mcp.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mcp.DefaultTimeout)
	defer cancel()
	if in.Enabled {
		release, err := service.ReserveMCP(ctx, c.GetUserId(), id, bson.NewObjectId().Hex())
		if err != nil {
			return c.mcpError(err)
		}
		defer release()
	}
	if err := s.Connect(ctx, c.GetUserId(), id, in); err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}
func (c Api2) MCPClearCredential(id string) revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	if err := s.ClearCredential(c.Request.Context(), c.GetUserId(), id); err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(info.Re{Ok: true})
}
func (c Api2) MCPTools() revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	var in struct {
		ServiceIDs []string `json:"serviceIds"`
		Query      string   `json:"query"`
		Offset     int      `json:"offset"`
		Limit      int      `json:"limit"`
		Refresh    bool     `json:"refresh"`
	}
	if c.mcpBody(&in) != nil || len(in.ServiceIDs) > 20 || len(in.Query) > 200 || in.Offset < 0 {
		return c.mcpError(mcp.ErrInvalid)
	}
	if in.Limit == 0 {
		in.Limit = 10
	}
	if in.Limit < 1 || in.Limit > 20 {
		return c.mcpError(mcp.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mcp.DefaultTimeout)
	defer cancel()
	tools, total, err := s.Search(ctx, c.GetUserId(), in.ServiceIDs, in.Query, in.Offset, in.Limit, in.Refresh, service.ReserveMCP)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Tools": tools, "Total": total})
}
func (c Api2) MCPCall() revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	var in mcp.CallInput
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	owner, token := c.GetUserId(), c.GetApi2Token()
	identity := func(ctx context.Context) (bool, error) { return service.AIIdentity(ctx, s.DB, owner, token) }
	r, err := s.Call(c.Request.Context(), owner, in, service.ReserveMCP, identity)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Call": r})
}
func (c Api2) MCPReceipt(id string) revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	r, err := s.Receipt(ctx, c.GetUserId(), id)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Call": r})
}
func (c Api2) MCPCancel(id string) revel.Result {
	s, denied := c.mcpStore(false)
	if denied != nil {
		return denied
	}
	if err := s.Cancel(c.Request.Context(), c.GetUserId(), id); err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Status": "stopRequested"})
}

// MCPRegistrySearch exposes only fixed-origin, read-only directory queries to administrators.
func (c Api2) MCPRegistrySearch() revel.Result {
	if !configService.IsAdmin(c.GetUserId()) {
		c.Response.Status = 403
		return c.RenderJSON(info.Re{Ok: false, Msg: "noPermission"})
	}
	var in struct {
		Queries []string `json:"queries"`
	}
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	result, err := mcp.RegistrySearch(ctx, in.Queries)
	if err != nil {
		if errors.Is(err, mcp.ErrInvalid) {
			return c.mcpError(err)
		}
		c.Response.Status = 502
		return c.RenderJSON(info.Re{Ok: false, Msg: "mcpRegistryUnavailable"})
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Registry": result})
}

func (c Api2) MCPPreviewService() revel.Result {
	s, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	var in struct {
		mcp.ServiceInput
		PreviewCredential string `json:"previewCredential"`
		PublicOnly        bool   `json:"publicOnly"`
	}
	if c.mcpBody(&in) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	in.TestOwner = c.GetUserId()
	ctx, cancel := context.WithTimeout(c.Request.Context(), mcp.DefaultTimeout)
	defer cancel()
	release, err := service.ReserveMCPPreview(ctx, c.GetUserId())
	if err != nil {
		return c.mcpError(err)
	}
	defer release()
	if in.PublicOnly {
		s.Remote = mcp.HTTPRemote{Version: s.ClientVersion}
	}
	tools, proof, err := s.Preview(ctx, in.ServiceInput, in.PreviewCredential)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Tools": tools, "TestToken": proof})
}

func (c Api2) mcpDiscoveryError(err error) revel.Result {
	if errors.Is(err, mcp.ErrNotFound) {
		c.Response.Status = 410
		return c.RenderJSON(info.Re{Ok: false, Msg: "mcpDiscoveryExpired"})
	}
	return c.mcpError(err)
}

func (c Api2) MCPDiscoverySearch() revel.Result {
	store, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	limits, err := service.MCPDiscoverySettings()
	if err != nil {
		return c.mcpError(err)
	}
	var input service.MCPDiscoverySearchInput
	if c.mcpBody(&input) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	result, err := service.MCPDiscoverySearch(c.Request.Context(), store, c.GetUserId(), limits, input)
	if err != nil {
		return c.mcpDiscoveryError(err)
	}
	return c.RenderJSON(result)
}

func (c Api2) MCPDiscoveryConfirm() revel.Result {
	store, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	if _, err := service.MCPDiscoverySettings(); err != nil {
		return c.mcpError(err)
	}
	var input struct {
		SearchID        string `json:"searchId"`
		SuggestionID    string `json:"suggestionId"`
		Endpoint        string `json:"endpoint"`
		Auth            string `json:"auth"`
		Header          string `json:"header"`
		FreeEvidence    string `json:"freeEvidence"`
		CapabilityNotes string `json:"capabilityNotes"`
		CredentialURL   string `json:"credentialUrl"`
	}
	if c.mcpBody(&input) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	candidate, err := service.MCPDiscoveryConfirm(c.Request.Context(), store, c.GetUserId(), input.SearchID, input.SuggestionID, input.Endpoint, input.Auth, input.Header, input.FreeEvidence, input.CapabilityNotes, input.CredentialURL)
	if err != nil {
		return c.mcpDiscoveryError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "candidate": candidate})
}

func (c Api2) MCPDiscoveryProbe() revel.Result {
	store, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	limits, err := service.MCPDiscoverySettings()
	if err != nil {
		return c.mcpError(err)
	}
	var input struct {
		SearchID     string   `json:"searchId"`
		CandidateIDs []string `json:"candidateIds"`
	}
	if c.mcpBody(&input) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	result, err := service.MCPDiscoveryProbe(c.Request.Context(), store, c.GetUserId(), input.SearchID, input.CandidateIDs, limits)
	if err != nil {
		return c.mcpDiscoveryError(err)
	}
	return c.RenderJSON(result)
}

func (c Api2) MCPDiscoveryPreview() revel.Result {
	_, denied := c.mcpStore(true)
	if denied != nil {
		return denied
	}
	if _, err := service.MCPDiscoverySettings(); err != nil {
		return c.mcpError(err)
	}
	var input struct {
		SearchID    string `json:"searchId"`
		CandidateID string `json:"candidateId"`
	}
	if c.mcpBody(&input) != nil {
		return c.mcpError(mcp.ErrInvalid)
	}
	tools, token, err := service.MCPDiscoveryPreview(c.GetUserId(), input.SearchID, input.CandidateID)
	if err != nil {
		return c.mcpError(err)
	}
	return c.RenderJSON(map[string]interface{}{"Ok": true, "Tools": tools, "TestToken": token})
}
