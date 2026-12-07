//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package watchpositions

import (
	"context"

	"github.com/google/uuid"

	streams "github.com/Kerefall/template/internal/stream/positions"
)

type usecase interface {
	Watch(ctx context.Context, tripID uuid.UUID) (*streams.Subscription, error)
}
