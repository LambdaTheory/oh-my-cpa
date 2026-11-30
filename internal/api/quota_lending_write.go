package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

// The console's write path: apply one pool's recommendation, preview and run a
// revert, and read the adjustment log. The engine owns every rule; these
// handlers only decode the allowlisted shape, bind the request's gateway and
// advice, and map domain errors to the contract's HTTP codes.

const maxLendingApplyBody = 256 << 10

var errLendingAdviceIncomplete = errors.New("lending advice is incomplete")

// lendingWriteGrace covers what a batch still does after its budget is spent:
// record the batch summary, each card's snapshot and each adjustment, and read
// one live value back. Each of those is bounded by the engine's five-second
// record timeout, and the response can only be built once they finish.
const lendingWriteGrace = 30 * time.Second

// extendLendingWriteDeadline replaces the server-wide 30-second write deadline on
// the routes that run a batch. The budget alone can be two minutes, and the
// shortest allowed budget equals the server default: without this, a batch that
// runs out of its budget at 30 seconds is cut off at the connection before the
// per-card outcome - the whole result page - can be sent. The extension is scoped
// to these handlers; every other route keeps the server's deadline.
func (h *Handler) extendLendingWriteDeadline(writer http.ResponseWriter) {
	budget := h.cfg.Lending.BatchTimeout
	if budget <= 0 {
		budget = lending.DefaultBatchTimeout
	}
	_ = http.NewResponseController(writer).SetWriteDeadline(time.Now().Add(budget + lendingWriteGrace))
}

func (h *Handler) postQuotaLendingApply(writer http.ResponseWriter, request *http.Request) {
	h.extendLendingWriteDeadline(writer)
	engine := h.lendingEngineOrError(writer)
	if engine == nil {
		return
	}
	// The master switch is checked before the body is decoded: a closed switch
	// answers 409 lending_disabled, never a 400 about a malformed request.
	if err := engine.CheckWriteAllowed(request.Context()); err != nil {
		h.writeLendingError(writer, err)
		return
	}
	client, ok := h.managementClientOrError(writer, request)
	if !ok {
		return
	}
	var body lendingApplyRequestDTO
	if !readLendingJSON(writer, request, &body) {
		return
	}
	session := h.lendingSession(request, client)
	result, err := engine.Apply(request.Context(), session, body.toDomain())
	if err != nil {
		h.writeLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingApplyResult(result))
}

func (h *Handler) getQuotaLendingRevertPreview(writer http.ResponseWriter, request *http.Request) {
	engine := h.lendingEngineOrError(writer)
	if engine == nil {
		return
	}
	client, ok := h.managementClientOrError(writer, request)
	if !ok {
		return
	}
	preview, err := engine.PreviewRevert(request.Context(), h.lendingSession(request, client), chi.URLParam(request, "batchID"))
	if err != nil {
		h.writeLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingRevertPreview(preview))
}

func (h *Handler) postQuotaLendingRevert(writer http.ResponseWriter, request *http.Request) {
	h.extendLendingWriteDeadline(writer)
	engine := h.lendingEngineOrError(writer)
	if engine == nil {
		return
	}
	if err := engine.CheckWriteAllowed(request.Context()); err != nil {
		h.writeLendingError(writer, err)
		return
	}
	client, ok := h.managementClientOrError(writer, request)
	if !ok {
		return
	}
	result, err := engine.Revert(request.Context(), h.lendingSession(request, client), chi.URLParam(request, "batchID"))
	if err != nil {
		h.writeLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingApplyResult(result))
}

func (h *Handler) getQuotaLendingAdjustments(writer http.ResponseWriter, request *http.Request) {
	engine := h.lendingEngineOrError(writer)
	if engine == nil {
		return
	}
	query := lending.AdjustmentQuery{
		Provider: strings.TrimSpace(request.URL.Query().Get("provider")),
		PoolID:   strings.TrimSpace(request.URL.Query().Get("pool_id")),
		Cursor:   strings.TrimSpace(request.URL.Query().Get("cursor")),
	}
	if raw := strings.TrimSpace(request.URL.Query().Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeLendingCode(writer, http.StatusBadRequest, "invalid_request", "limit must be an integer")
			return
		}
		query.Limit = limit
	}
	switch source := lending.Source(strings.TrimSpace(request.URL.Query().Get("source"))); source {
	case "":
	case lending.SourceManual, lending.SourceAuto:
		query.Source = source
	default:
		writeLendingCode(writer, http.StatusBadRequest, "invalid_request", "unknown source")
		return
	}
	page, err := engine.Adjustments(request.Context(), query)
	if err != nil {
		h.writeLendingError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, projectLendingAdjustments(page))
}

func (h *Handler) lendingEngineOrError(writer http.ResponseWriter) *lending.Engine {
	if h.lending == nil {
		writeLendingCode(writer, http.StatusServiceUnavailable, "lending_unavailable", "the lending write engine is not wired")
		return nil
	}
	return h.lending
}

// lendingSession binds one request to the gateway, the same projection the page
// reads, and the audit identity. The advice is recomputed inside the write
// window by the engine, not passed in by the client.
func (h *Handler) lendingSession(request *http.Request, client *management.Client) lending.Session {
	return lending.Session{
		Gateway: lendingGateway{client: client},
		// The engine refuses a revert while the managed loop holds the provider
		// (running or idle), so the console points the operator at "pause" instead
		// of racing the next pass.
		ManagedState: h.lendingManagedState,
		Advice: func(ctx context.Context) (quota.LendingResult, error) {
			overview, err := h.buildQuotaOverview(ctx, client)
			if err != nil {
				return quota.LendingResult{}, err
			}
			if overview.lendingResult == nil {
				return quota.LendingResult{}, errLendingAdviceIncomplete
			}
			return *overview.lendingResult, nil
		},
		Audit: lending.AuditMeta{
			RequestID:       getOrGenerateRequestID(request),
			SourceSummary:   requestSourceSummary(request),
			ClientRequestID: clientRequestID(request),
		},
	}
}

func (b lendingApplyRequestDTO) toDomain() lending.ApplyRequest {
	cards := make([]lending.ApplyCard, 0, len(b.Cards))
	for _, card := range b.Cards {
		cards = append(cards, lending.ApplyCard{
			AuthIndex:       card.AuthIndex,
			Name:            card.Name,
			CurrentPriority: card.CurrentPriority,
			TargetPriority:  card.TargetPriority,
		})
	}
	return lending.ApplyRequest{PoolID: b.PoolID, Cards: cards, Source: lending.SourceManual}
}

func readLendingJSON(writer http.ResponseWriter, request *http.Request, value any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, maxLendingApplyBody)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeLendingCode(writer, http.StatusBadRequest, "invalid_request", "the request body is invalid")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeLendingCode(writer, http.StatusBadRequest, "invalid_request", "the request body must contain one JSON object")
		return false
	}
	return true
}

// writeLendingError maps the engine's stable errors to the contract's codes.
// Anything else came from CPA or the repository and keeps the facade's mapping.
func (h *Handler) writeLendingError(writer http.ResponseWriter, err error) {
	var poolBusy *lending.PoolBusyError
	var managedActive *lending.ManagedActiveError
	switch {
	case errors.Is(err, lending.ErrLendingDisabled):
		writeLendingCode(writer, http.StatusConflict, "lending_disabled", "the lending master switch is off")
	case errors.Is(err, lending.ErrInvalidRequest):
		writeLendingCode(writer, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, lending.ErrBatchNotFound):
		writeLendingCode(writer, http.StatusNotFound, "lending_batch_not_found", "the lending batch does not exist")
	case errors.As(err, &poolBusy):
		writeJSON(writer, http.StatusConflict, map[string]any{
			"error":           "another lending batch is already writing this pool",
			"code":            "lending_batch_busy",
			"active_batch_id": poolBusy.ActiveBatchID,
		})
	case errors.Is(err, lending.ErrRevertExpired):
		writeLendingCode(writer, http.StatusConflict, "revert_expired", "the revert window has expired")
	case errors.Is(err, lending.ErrRevertNotAllowed):
		writeLendingCode(writer, http.StatusConflict, "revert_not_allowed", "a revert batch cannot be reverted")
	case errors.As(err, &managedActive):
		writeJSON(writer, http.StatusConflict, map[string]any{
			"error":    "pause the managed loop before reverting",
			"code":     "lending_managed_active",
			"provider": managedActive.Provider,
			"state":    string(managedActive.State),
		})
	case errors.Is(err, lending.ErrManagedActive):
		writeLendingCode(writer, http.StatusConflict, "lending_managed_active", "pause the managed loop before reverting")
	case errors.Is(err, lending.ErrWriteBusy):
		writeLendingCode(writer, http.StatusServiceUnavailable, "write_busy", "another management write is in progress")
	case errors.Is(err, lending.ErrRecordUnavailable):
		writeLendingCode(writer, http.StatusInternalServerError, "lending_record_failed", "the lending record could not be written")
	case errors.Is(err, lending.ErrStoreUnavailable):
		writeLendingCode(writer, http.StatusInternalServerError, "lending_store_error", "the lending tables could not be read or written")
	default:
		writeCPAFacadeError(writer, err)
	}
}

func writeLendingCode(writer http.ResponseWriter, status int, code, message string) {
	writeJSON(writer, status, map[string]any{"error": message, "code": code})
}
