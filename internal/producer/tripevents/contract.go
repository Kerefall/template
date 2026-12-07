//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package tripevents

import (
	"context"

	"github.com/Kerefall/template/internal/model"
)

type (
	producer interface {
		Produce(ctx context.Context, msg model.Message) error
	}

	metrics interface {
		EventPublished(ctx context.Context, eventType string, ok bool)
	}
)
