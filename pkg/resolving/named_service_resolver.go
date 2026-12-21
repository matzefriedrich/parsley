package resolving

import (
	"context"

	"github.com/matzefriedrich/parsley/internal/core"
	"github.com/matzefriedrich/parsley/pkg/types"
)

// NamedServiceResolverActivatorFunc defines a function for resolving named services.
type NamedServiceResolverActivatorFunc[T any] func(context.Context, types.Resolver) func(string) (T, error)

// CreateNamedServiceResolverActivatorFunc creates a NamedServiceResolverActivatorFunc for resolving named services.
func CreateNamedServiceResolverActivatorFunc[T any]() NamedServiceResolverActivatorFunc[T] {
	return func(ctx context.Context, resolver types.Resolver) func(string) (T, error) {
		var nilInstance T
		requiredServices, _ := ResolveRequiredServices[func() types.NamedService[T]](ctx, resolver)
		return func(name string) (T, error) {
			for _, service := range requiredServices {
				s := service()
				if s.Name() == name {
					return activateNamedService[T](ctx, resolver, s)
				}
			}
			return nilInstance, types.NewResolverError("failed to resolve named service")
		}
	}
}

// activateNamedService resolves the registration of the named service, so that the instance is cached and disposed
// according to its lifetime scope.
func activateNamedService[T any](ctx context.Context, resolver types.Resolver, service types.NamedService[T]) (T, error) {
	if registered, ok := service.(core.RegisteredService); ok {
		instance, resolved, err := core.TryResolveAs[T](ctx, resolver, registered.Registration())
		if resolved {
			return instance, err
		}
	}
	return Activate[T](ctx, resolver, service.ActivatorFunc())
}
