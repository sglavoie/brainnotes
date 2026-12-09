package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

const (
	propertyValueAPIRoutePath         = "/api/properties/value"
	propertyPreviewAPIRoutePath       = "/api/properties/preview"
	propertyApplyAPIRoutePath         = "/api/properties/apply"
	propertySchemaPreviewAPIRoutePath = "/api/properties/schema/preview"
	propertySchemaApplyAPIRoutePath   = "/api/properties/schema/apply"

	// propertyRequestBodyLimit bounds a mutation request body. A property edit
	// carries a handful of values and a note selection, never a document.
	propertyRequestBodyLimit = 1 << 20
)

type propertyMutationRequest = propworkbench.Mutation
type propertyValueRequest = propworkbench.ValueEdit
type propertySchemaRequest = propworkbench.SchemaEdit
type propertySchemaDefinition = propworkbench.Definition
type propertyActionKind = propworkbench.Action
type propertySchemaOp = propworkbench.SchemaOp

const (
	propertyActionSet          = propworkbench.Set
	propertyActionUnset        = propworkbench.Unset
	propertyActionReplaceValue = propworkbench.ReplaceValue
	propertyActionRename       = propworkbench.Rename
	propertyActionRepair       = propworkbench.Repair
	propertyValueOpReplace     = propworkbench.Replace
	propertyValueOpListAdd     = propworkbench.ListAdd
	propertySchemaOpUpsert     = propworkbench.Upsert
	propertySchemaOpDelete     = propworkbench.Delete
)

// propertyApplyRequest redeems a preview receipt with no plan of its
// own, so an apply can never describe work the preview did not show.
type propertyApplyRequest struct {
	Token       string `json:"token"`
	PreviewID   string `json:"preview_id"`
	OperationID string `json:"operation_id,omitempty"`
}

// errRequestBodyTooLarge marks a JSON body refused for its size rather than its
// shape. writeManagementError answers it with 413, the same status requestGuard
// gives a body whose declared length is already over the bound, so a chunked or
// under-declared body is not reported as malformed JSON instead.
var errRequestBodyTooLarge = errors.New("request body too large")

// decodePropertyRequest reads a bounded JSON body holding exactly one value into
// dst.
//
// The bound is a MaxBytesReader rather than a LimitReader: a LimitReader ends an
// oversized body at the limit as if it were complete, so the refusal surfaced
// as a syntax error. The ResponseWriter is nil because requestGuard already
// wrapped this body with one, which is what closes the connection after an
// overrun; this reader only tightens the bound for these routes.
func decodePropertyRequest(r *http.Request, dst any) error {
	if r.Body == nil {
		return noteops.Errorf(noteops.CodeInvalidRequest, "properties: request body is required")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, propertyRequestBodyLimit))
	if err := decoder.Decode(dst); err != nil {
		return propertyRequestBodyError("properties: invalid request body", err)
	}
	if err := decoder.Decode(&json.RawMessage{}); err != io.EOF {
		return propertyRequestBodyError("properties: request body must hold a single JSON value", err)
	}
	return nil
}

// propertyRequestBodyError classifies a failed body read: an overrun is the
// too-large refusal, anything else is a malformed request.
func propertyRequestBodyError(message string, err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return noteops.WrapError(noteops.CodeInvalidRequest,
			fmt.Sprintf("properties: request body exceeds %d bytes", tooLarge.Limit),
			fmt.Errorf("%w: %w", errRequestBodyTooLarge, err))
	}
	if err == nil {
		return noteops.Errorf(noteops.CodeInvalidRequest, "%s", message)
	}
	return noteops.WrapError(noteops.CodeInvalidRequest, message, err)
}

// checkPropertyCSRF accepts the token from the request header, falling back to
// the token carried in the JSON body for clients that cannot set headers.
func (s *Server) checkPropertyCSRF(r *http.Request, bodyToken string) error {
	token := strings.TrimSpace(r.Header.Get(csrfHeaderName))
	if token == "" {
		token = strings.TrimSpace(bodyToken)
	}
	if !csrfTokenMatches(s.csrfToken, token) {
		return noteops.Errorf(noteops.CodeForbidden, "csrf token required")
	}
	return nil
}

// requirePropertyPost rejects anything but a POST and advertises the allowed
// method, so a mistaken GET cannot reach a write path.
func requirePropertyPost(w http.ResponseWriter, r *http.Request, route string) bool {
	if r.URL.Path != route {
		http.NotFound(w, r)
		return false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeManagementErrorStatus(w, http.StatusMethodNotAllowed, noteops.Errorf(noteops.CodeInvalidRequest, "method not allowed"))
		return false
	}
	return true
}

func (s *Server) parsePropertyMutationRequest(r *http.Request) (propertyMutationRequest, error) {
	var body struct {
		propertyMutationRequest
		Token string `json:"token"`
	}
	if err := decodePropertyRequest(r, &body); err != nil {
		return propertyMutationRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, body.Token); err != nil {
		return propertyMutationRequest{}, err
	}
	return body.propertyMutationRequest.Normalized()
}

func (s *Server) parsePropertyApplyRequest(r *http.Request) (propertyApplyRequest, error) {
	var req propertyApplyRequest
	if err := decodePropertyRequest(r, &req); err != nil {
		return propertyApplyRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, req.Token); err != nil {
		return propertyApplyRequest{}, err
	}
	req.Token = ""
	req.PreviewID = strings.TrimSpace(req.PreviewID)
	if req.OperationID != "" && !validOperationID(req.OperationID) {
		return propertyApplyRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "invalid operation ID")
	}
	if req.PreviewID == "" {
		return propertyApplyRequest{}, noteops.Errorf(noteops.CodePreviewRequired, "properties: preview required")
	}
	return req, nil
}

func (s *Server) parsePropertyValueRequest(r *http.Request) (propertyValueRequest, error) {
	var body struct {
		propertyValueRequest
		Token string `json:"token"`
	}
	if err := decodePropertyRequest(r, &body); err != nil {
		return propertyValueRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, body.Token); err != nil {
		return propertyValueRequest{}, err
	}
	req := body.propertyValueRequest
	if req.OperationID != "" && !validOperationID(req.OperationID) {
		return propertyValueRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "invalid operation ID")
	}
	return req.Normalized()
}

func (s *Server) parsePropertySchemaRequest(r *http.Request) (propertySchemaRequest, error) {
	var body struct {
		propertySchemaRequest
		Token string `json:"token"`
	}
	if err := decodePropertyRequest(r, &body); err != nil {
		return propertySchemaRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, body.Token); err != nil {
		return propertySchemaRequest{}, err
	}
	return body.propertySchemaRequest.Normalized()
}
