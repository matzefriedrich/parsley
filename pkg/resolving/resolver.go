package resolving

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/matzefriedrich/parsley/internal"
	"github.com/matzefriedrich/parsley/internal/core"
	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/types"
)

type resolver struct {
	registry        types.ServiceRegistry
	globalInstances *core.InstanceBag
}

// ResolveRequiredServices resolves all registered services of a specified type T using the given resolver and context.
func ResolveRequiredServices[T any](ctx context.Context, resolver types.Resolver) ([]T, error) {
	t := reflect.TypeOf((*T)(nil)).Elem()
	switch t.Kind() {
	case reflect.Func:
	case reflect.Interface:
	case reflect.Pointer:
	case reflect.Slice:
	case reflect.Struct:
	default:
		return []T{}, types.NewResolverErrorForType[T](types.ErrorActivatorFunctionInvalidReturnType)
	}
	resolvedInstances, err := resolver.Resolve(ctx, types.MakeServiceType[T]())
	if err != nil {
		return []T{}, err
	}

	result := make([]T, 0, len(resolvedInstances))
	for _, instance := range resolvedInstances {
		result = append(result, instance.(T))
	}
	return result, err
}

// ResolveRequiredService resolves a single service instance of the specified type using the given resolver and context.
// The method can return the following errors: ErrorCannotResolveService, ErrorAmbiguousServiceInstancesResolved.
func ResolveRequiredService[T any](ctx context.Context, resolver types.Resolver) (T, error) {
	var nilInstance T
	services, err := ResolveRequiredServices[T](ctx, resolver)
	if err != nil {
		return nilInstance, err
	}
	if len(services) == 1 {
		return services[0], nil
	} else if len(services) > 1 {
		return nilInstance, types.NewResolverErrorForType[T](types.ErrorAmbiguousServiceInstancesResolved)
	}
	return nilInstance, types.NewResolverErrorForType[T](types.ErrorCannotResolveService)
}

// NewResolver creates and returns a new Resolver instance based on the provided ServiceRegistry.
func NewResolver(registry types.ServiceRegistry) types.Resolver {
	r := &resolver{
		registry:        registry,
		globalInstances: core.NewGlobalInstanceBag(registry.GetTeardownOrder()),
	}
	_ = registration.RegisterInstance[types.Resolver](registry, r)
	return r
}

func detectCircularDependency(sr types.ServiceRegistration, consumer types.DependencyInfo) error {
	stack := internal.MakeStack[types.DependencyInfo]()
	if consumer != nil {
		stack.Push(consumer)
		for stack.Any() {
			next := stack.Pop()
			if next.Registration().Id() == sr.Id() {
				return types.NewResolverError(types.ErrorCircularDependencyDetected, types.ForServiceTypeByName(next.ServiceTypeName()))
			}
			parent := next.Consumer()
			if parent != nil {
				stack.Push(parent)
			}
		}
	}
	return nil
}

func (r *resolver) createResolverRegistryAccessor(resolverOptions ...types.ResolverOptionsFunc) (types.ServiceRegistryAccessor, error) {
	if len(resolverOptions) > 0 {
		transientRegistry := r.registry.CreateLinkedRegistry()
		err := applyResolverOptions(transientRegistry, resolverOptions...)
		if err != nil {
			return nil, err
		}
		return registration.NewMultiRegistryAccessor(transientRegistry, r.registry), nil
	}
	return r.registry, nil
}

// Resolve returns a list of instances associated with the specified service type.
func (r *resolver) Resolve(ctx context.Context, serviceType types.ServiceType) ([]interface{}, error) {
	return r.ResolveWithOptions(ctx, serviceType)
}

// ResolveWithOptions resolves instances for the given service type with the provided resolver options.
func (r *resolver) ResolveWithOptions(ctx context.Context, serviceType types.ServiceType, resolverOptions ...types.ResolverOptionsFunc) ([]any, error) {

	registry, registryErr := r.createResolverRegistryAccessor(resolverOptions...)
	if registryErr != nil {
		return nil, types.NewResolverError("failed to create resolver service registry", types.WithCause(registryErr))
	}

	serviceRegistrationList, found := registry.TryGetServiceRegistrations(serviceType)
	if !found {
		return nil, types.NewResolverError(types.ErrorServiceTypeNotRegistered, types.ForServiceTypeByName(serviceType.Name()))
	}

	resolution := core.NewResolution()
	resolvedInstances := make([]any, 0)

	for _, serviceRegistration := range serviceRegistrationList.Registrations() {
		instance, failure := r.resolveRegistration(ctx, registry, serviceRegistration, resolution)
		if failure != nil {
			return nil, newResolutionError(ctx, resolution, failure)
		}
		resolvedInstances = append(resolvedInstances, instance)
	}

	resolution.Commit()
	return resolvedInstances, nil
}

// resolutionFailure describes why a service registration could not be resolved.
type resolutionFailure struct {
	message         string
	cause           error
	serviceTypeName string
}

// resolveRegistration builds the dependency graph of the given registration and instantiates it.
func (r *resolver) resolveRegistration(ctx context.Context, registry types.ServiceRegistryAccessor, serviceRegistration types.ServiceRegistration, resolution *core.Resolution) (any, *resolutionFailure) {
	// The error is always nil for the root, which has no consumer.
	root, _ := r.makeDependencyInfo(ctx, serviceRegistration, serviceRegistration, nil, resolution)
	resolverStack, failure := r.buildDependencyGraph(ctx, registry, root, resolution)
	if failure != nil {
		return nil, failure
	}

	instances := core.NewInstancesBag(r.globalInstances, types.LifetimeTransient, nil)
	for resolverStack.Any() {
		next := resolverStack.Pop()
		if err := instantiate(ctx, instances, next, resolution); err != nil {
			return nil, &resolutionFailure{message: types.ErrorCannotResolveService, cause: err, serviceTypeName: next.ServiceTypeName()}
		}
	}

	return root.Instance(), nil
}

func (r *resolver) makeDependencyInfo(ctx context.Context, rootRegistration types.ServiceRegistration, dependencyRegistration types.ServiceRegistration, consumer types.DependencyInfo, resolution *core.Resolution) (types.DependencyInfo, error) {
	instance, _ := r.globalInstances.TryResolveInstance(ctx, rootRegistration, resolution)
	err := detectCircularDependency(dependencyRegistration, consumer)
	if err != nil {
		return nil, err
	}
	return registration.NewDependencyInfo(dependencyRegistration, instance, consumer), nil
}

// buildDependencyGraph traverses the dependencies of root and returns them in a stack that yields every dependency
// before its consumer.
func (r *resolver) buildDependencyGraph(ctx context.Context, registry types.ServiceRegistryAccessor, root types.DependencyInfo, resolution *core.Resolution) (internal.Stack[types.DependencyInfo], *resolutionFailure) {
	resolverStack := internal.MakeStack[types.DependencyInfo]()
	stack := internal.MakeStack[types.DependencyInfo](root)
	for stack.Any() {
		next := stack.Pop()
		resolverStack.Push(next)
		for _, requiredService := range next.RequiredServiceTypes() {
			requiredServiceRegistration, isRegistered := registry.TryGetSingleServiceRegistration(requiredService)
			if !isRegistered {
				return nil, &resolutionFailure{message: types.ErrorServiceTypeNotRegistered, serviceTypeName: requiredService.Name()}
			}
			resolution.AddDependency(next.Registration(), requiredServiceRegistration)
			child, err := r.makeDependencyInfo(ctx, root.Registration(), requiredServiceRegistration, next, resolution)
			if err != nil {
				return nil, &resolutionFailure{message: types.ErrorCannotBuildDependencyGraph, cause: err, serviceTypeName: requiredService.Name()}
			}
			if child.HasInstance() { // skip traversal if instance is already present
				continue
			}
			next.AddRequiredServiceInfo(child)
			stack.Push(child)
		}
	}
	return resolverStack, nil
}

// instantiate assigns an instance to the given dependency, reusing a cached one if available.
func instantiate(ctx context.Context, instances *core.InstanceBag, dependency types.DependencyInfo, resolution *core.Resolution) error {
	dependencyRegistration := dependency.Registration()
	cached, found := instances.TryResolveInstance(ctx, dependencyRegistration, resolution)
	if found {
		_ = dependency.SetInstance(cached)
		return nil
	}

	instance, err := dependency.CreateInstance(ctx)
	if err != nil {
		return err
	}

	instances.KeepInstance(ctx, dependencyRegistration, instance, resolution)
	return nil
}

// newResolutionError rolls back the failed resolve operation and creates the error to be returned. Disposal errors are
// appended to the cause, so that they do not mask the original failure.
func newResolutionError(ctx context.Context, resolution *core.Resolution, failure *resolutionFailure) error {
	cause := failure.cause
	if disposeErr := resolution.Rollback(ctx); disposeErr != nil {
		if cause == nil {
			cause = errors.New(failure.message)
		}
		cause = fmt.Errorf("%w (teardown errors: %w)", cause, disposeErr)
	}
	serviceTypeName := types.ForServiceTypeByName(failure.serviceTypeName)
	return types.NewResolverError(failure.message, types.WithCause(cause), serviceTypeName)
}

func (r *resolver) Shutdown(ctx context.Context) error {
	return r.globalInstances.Dispose(ctx)
}

var _ types.Resolver = &resolver{}
