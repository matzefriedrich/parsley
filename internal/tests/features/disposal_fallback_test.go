package features

import (
	"testing"

	"github.com/matzefriedrich/parsley/pkg/features"
	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/resolving"
	"github.com/matzefriedrich/parsley/pkg/types"
	"github.com/stretchr/testify/assert"
)

// decoratedResolver wraps a resolver and thereby hides its ability to resolve registrations.
type decoratedResolver struct {
	types.Resolver
}

func Test_Lazy_and_named_services_fall_back_to_untracked_activation_with_a_custom_resolver(t *testing.T) {

	// Arrange
	registry := registration.NewServiceRegistry()
	_ = features.RegisterLazy[*disposableProduct](registry, newDisposableProductFactory("lazy", nil), types.LifetimeSingleton)
	_ = features.RegisterNamed[*disposableProduct](registry,
		registration.NamedServiceRegistration("a", newDisposableProductFactory("a", nil), types.LifetimeSingleton))

	inner := resolving.NewResolver(registry)
	sut := decoratedResolver{Resolver: inner}
	ctx := resolving.NewScopedContext(t.Context())

	// The registry hands out the inner resolver, so the decorator is injected with resolver options.
	useDecorator := func(r types.ServiceRegistry) error {
		return registration.RegisterInstance[types.Resolver](r, sut)
	}
	lazies, lazyErr := inner.ResolveWithOptions(ctx, types.MakeServiceType[features.Lazy[*disposableProduct]](), useDecorator)
	factories, factoryErr := inner.ResolveWithOptions(ctx, types.MakeServiceType[func(string) (*disposableProduct, error)](), useDecorator)
	assert.NoError(t, lazyErr)
	assert.NoError(t, factoryErr)

	// Act
	lazyProduct := lazies[0].(features.Lazy[*disposableProduct]).Value(ctx)
	namedProduct, err := factories[0].(func(string) (*disposableProduct, error))("a")
	_ = inner.Shutdown(ctx)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, 0, lazyProduct.disposed)
	assert.Equal(t, 0, namedProduct.disposed)
}

func Test_Named_service_resolution_fails_for_an_incompatible_instance_type(t *testing.T) {

	// Arrange
	registry := registration.NewServiceRegistry()
	_ = features.RegisterNamed[dataService](registry,
		registration.NamedServiceRegistration("a", newDisposableProductFactory("a", nil), types.LifetimeSingleton))

	sut := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	byName, _ := resolving.ResolveRequiredService[func(string) (dataService, error)](ctx, sut)

	// Act
	actual, err := byName("a")

	// Assert
	assert.ErrorContains(t, err, types.ErrorCannotResolveService)
	assert.Nil(t, actual)
}

func Test_Lazy_Value_returns_zero_value_for_an_invalid_activator(t *testing.T) {

	// Arrange
	registry := registration.NewServiceRegistry()
	err := features.RegisterLazy[*disposableProduct](registry, "not a function", types.LifetimeSingleton)

	sut := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	lazy, _ := resolving.ResolveRequiredService[features.Lazy[*disposableProduct]](ctx, sut)

	// Act
	actual := lazy.Value(ctx)

	// Assert
	assert.NoError(t, err)
	assert.Nil(t, actual)
}
