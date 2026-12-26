package inbound

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
)

func (s *Service) atHomeRefs(ctx context.Context, name string, refs domain.HomeRefs, cand, base *tryArm) error {
	for _, at := range []struct {
		arm *tryArm
		ref string
	}{{cand, refs.Ref}, {base, refs.BaseRef}} {
		if at.ref == "" {
			continue
		}
		file, err := s.specOn(ctx, name, domain.RunOn{HomeRef: at.ref})
		if err != nil {
			return fmt.Errorf("home %s: %w", at.ref, err)
		}
		at.arm.file.Commit = file.Commit
	}
	return nil
}
