//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package listpositions

import (
	"context"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/position"
)

type usecase interface {
	List(ctx context.Context, tripID uuid.UUID) ([]position.Position, error)
}
