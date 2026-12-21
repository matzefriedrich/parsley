package features

import (
	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/types"
)

// newPrivateRegistration creates a registration that is not visible to the resolution of its service type, but has a
// unique identifier and the lifecycle group of the registry. Returns nil if the activator function is invalid.
func newPrivateRegistration(registry types.ServiceRegistry, activatorFunc any, scope types.LifetimeScope) types.ServiceRegistration {
	linked := registry.CreateLinkedRegistry()
	serviceRegistration, _ := tryRegister(linked, activatorFunc, scope)
	return serviceRegistration
}

// tryRegister registers the activator function and returns the registration that has been added to the registry.
func tryRegister(registry types.ServiceRegistry, activatorFunc any, scope types.LifetimeScope) (types.ServiceRegistration, bool) {
	candidate, err := registration.CreateServiceRegistration(activatorFunc, scope)
	if err != nil {
		return nil, false
	}

	if err := registry.Register(activatorFunc, scope); err != nil {
		return nil, false
	}

	list, found := registry.TryGetServiceRegistrations(candidate.ServiceType())
	if !found {
		return nil, false
	}

	registrations := list.Registrations()
	return registrations[len(registrations)-1], true
}
