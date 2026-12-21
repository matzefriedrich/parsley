package registration

import (
	"slices"

	"github.com/matzefriedrich/parsley/pkg/types"
)

// groupedRegistry decorates a ServiceRegistry and assigns every registration made through it to a lifecycle group.
type groupedRegistry struct {
	types.ServiceRegistry
	group string
}

// InGroup returns a view of the given registry that assigns every service registered through it to the specified
// lifecycle group. The view holds no registrations of its own; they are added to the given registry. Registering a
// service through the view with a different lifecycle group results in a registry error.
//
// The view does not restrict lifetimes. A group may contain singleton and scoped services, but the teardown order does
// not apply across the two, see ServiceRegistry.SetTeardownOrder.
func InGroup(registry types.ServiceRegistry, group string) types.ServiceRegistry {
	return &groupedRegistry{
		ServiceRegistry: registry,
		group:           group,
	}
}

// Register adds a service registration to the lifecycle group of the view.
func (g *groupedRegistry) Register(activatorFunc any, lifetimeScope types.LifetimeScope) error {
	return g.RegisterWithOptions(activatorFunc, lifetimeScope)
}

// RegisterWithOptions adds a service registration with the given lifecycle options to the lifecycle group of the view.
func (g *groupedRegistry) RegisterWithOptions(activatorFunc any, lifetimeScope types.LifetimeScope, options ...types.LifecycleOption) error {
	groupedOptions := append(slices.Clip(options), types.InLifecycleGroup(g.group))
	return g.ServiceRegistry.RegisterWithOptions(activatorFunc, lifetimeScope, groupedOptions...)
}

// RegisterModule registers one or more modules, keeping their registrations in the lifecycle group of the view.
func (g *groupedRegistry) RegisterModule(modules ...types.ModuleFunc) error {
	groupedModules := make([]types.ModuleFunc, 0, len(modules))
	for _, module := range modules {
		groupedModules = append(groupedModules, g.groupedModule(module))
	}
	return g.ServiceRegistry.RegisterModule(groupedModules...)
}

// RegisterModuleIf registers one or more modules through the view if the provided condition is true.
func (g *groupedRegistry) RegisterModuleIf(condition bool, modules ...types.ModuleFunc) error {
	if !condition {
		return nil
	}
	return g.RegisterModule(modules...)
}

// CreateLinkedRegistry creates an empty linked registry which assigns its registrations to the same lifecycle group.
func (g *groupedRegistry) CreateLinkedRegistry() types.ServiceRegistry {
	return InGroup(g.ServiceRegistry.CreateLinkedRegistry(), g.group)
}

// CreateScope creates a scoped registry which assigns its registrations to the same lifecycle group.
func (g *groupedRegistry) CreateScope() types.ServiceRegistry {
	scope := g.ServiceRegistry.CreateScope()
	return InGroup(scope, g.group)
}

func (g *groupedRegistry) groupedModule(module types.ModuleFunc) types.ModuleFunc {
	return func(registry types.ServiceRegistry) error {
		return module(InGroup(registry, g.group))
	}
}

var _ types.ServiceRegistry = &groupedRegistry{}
