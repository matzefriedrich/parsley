package resolving

import (
	"context"

	"github.com/matzefriedrich/parsley/internal/core"
	"github.com/matzefriedrich/parsley/pkg/types"
)

// ResolveRegistration resolves the instance of the given service registration. Unlike Activate, the instance is cached
// and disposed according to the lifetime scope and the lifecycle group of the registration. This method supports
// internal infrastructure.
func (r *resolver) ResolveRegistration(ctx context.Context, serviceRegistration types.ServiceRegistration) (any, error) {
	resolution := core.NewResolution()
	instance, failure := r.resolveRegistration(ctx, r.registry, serviceRegistration, resolution)
	if failure != nil {
		return nil, newResolutionError(ctx, resolution, failure)
	}
	resolution.Commit()
	return instance, nil
}

var _ core.RegistrationResolver = &resolver{}
