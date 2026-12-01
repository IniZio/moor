package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

func (s *server) limitWait(_ context.Context, _ domain.Task) *waitView { return nil }

func (s *server) markLimits(_ context.Context, _ []domain.TaskListing, _ []rowView) {}
