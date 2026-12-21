package core

import (
	"context"

	"github.com/matzefriedrich/parsley/pkg/types"
)

// RegistrationResolver is implemented by resolvers that can resolve one specific service registration, applying its
// lifetime scope and lifecycle group.
type RegistrationResolver interface {
	ResolveRegistration(ctx context.Context, registration types.ServiceRegistration) (any, error)
}

// TryResolveAs resolves the given registration as an instance of type T. The second result is false if there is no
// registration, or the resolver cannot resolve registrations.
func TryResolveAs[T any](ctx context.Context, resolver types.Resolver, registration types.ServiceRegistration) (T, bool, error) {
	var nilInstance T

	registrationResolver, supported := resolver.(RegistrationResolver)
	if !supported || registration == nil {
		return nilInstance, false, nil
	}

	instance, err := registrationResolver.ResolveRegistration(ctx, registration)
	if err != nil {
		return nilInstance, true, err
	}

	compatible, ok := instance.(T)
	if !ok {
		return nilInstance, true, types.NewResolverError(types.ErrorCannotResolveService)
	}
	return compatible, true, nil
}

// RegisteredService is implemented by services that know the registration they have to be resolved with.
type RegisteredService interface {
	Registration() types.ServiceRegistration
}
