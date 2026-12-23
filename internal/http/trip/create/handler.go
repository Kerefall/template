// Package create - ручка POST /api/v1/trips.
package create

import (
	"context"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	api "github.com/Kerefall/template/internal/generated"
	"github.com/Kerefall/template/internal/http/domainerror"
	"github.com/Kerefall/template/internal/http/respond"
)

const maxBodyBytes = 1 << 20

type Handler struct {
	usecase usecase
	timeout time.Duration
	log     *slog.Logger
}

func New(usecase usecase, timeout time.Duration, log *slog.Logger) *Handler {
	return &Handler{usecase: usecase, timeout: timeout, log: log}
}

func (h *Handler) Handle(w http.ResponseWriter, r *http.Request, params api.CreateTripParams) {
	if !isJSON(r.Header.Get("Content-Type")) {
		domainerror.Write(w, r, h.log, domainerror.InvalidRequest("Content-Type must be application/json"))
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		domainerror.Write(w, r, h.log, domainerror.InvalidRequest("request body could not be read"))
		return
	}

	in, err := parseInput(body)
	if err != nil {
		domainerror.Write(w, r, h.log, err)
		return
	}

	in.IdempotencyKey = params.IdempotencyKey

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	result, err := h.usecase.Create(ctx, in)
	if err != nil {
		domainerror.Write(w, r, h.log, err)
		return
	}

	// Повтор с тем же ключом идемпотентности ничего не создал, поэтому 200.
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}

	w.Header().Set("Location", "/api/v1/trips/"+result.Trip.ID.String())
	respond.JSON(w, status, toResponse(result.Trip))
}

// isJSON проверяет тип тела. Параметры вроде charset=utf-8 допустимы. Отвечаем
// 400, а не 415: в контракте createTrip кода 415 нет.
func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)

	return err == nil && mediaType == "application/json"
}
