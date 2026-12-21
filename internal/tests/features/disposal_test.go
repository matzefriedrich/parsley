package features

import (
	"context"
	"testing"

	"github.com/matzefriedrich/parsley/pkg/features"
	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/resolving"
	"github.com/matzefriedrich/parsley/pkg/types"
	"github.com/stretchr/testify/assert"
)

type disposableProduct struct {
	name     string
	disposed int
	log      *[]string
}

func (p *disposableProduct) Dispose(_ context.Context) error {
	p.disposed++
	if p.log != nil {
		*p.log = append(*p.log, p.name)
	}
	return nil
}

func newDisposableProductFactory(name string, log *[]string) func() *disposableProduct {
	return func() *disposableProduct {
		return &disposableProduct{name: name, log: log}
	}
}

func Test_Lazy_Value_instance_is_disposed_according_to_lifetime(t *testing.T) {

	cases := []struct {
		name               string
		scope              types.LifetimeScope
		disposedByScope    int
		disposedByShutdown int
	}{
		{name: "singleton", scope: types.LifetimeSingleton, disposedByScope: 0, disposedByShutdown: 1},
		{name: "scoped", scope: types.LifetimeScoped, disposedByScope: 1, disposedByShutdown: 1},
		{name: "transient", scope: types.LifetimeTransient, disposedByScope: 0, disposedByShutdown: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			// Arrange
			registry := registration.NewServiceRegistry()
			_ = features.RegisterLazy[*disposableProduct](registry, newDisposableProductFactory("lazy", nil), tc.scope)

			sut := resolving.NewResolver(registry)
			ctx := resolving.NewScopedContext(t.Context())

			lazy, _ := resolving.ResolveRequiredService[features.Lazy[*disposableProduct]](ctx, sut)
			product := lazy.Value(ctx)

			// Act
			scopeErr := resolving.DisposeScope(ctx)
			disposedByScope := product.disposed
			shutdownErr := sut.Shutdown(ctx)

			// Assert
			assert.NoError(t, scopeErr)
			assert.NoError(t, shutdownErr)
			assert.Equal(t, tc.disposedByScope, disposedByScope)
			assert.Equal(t, tc.disposedByShutdown, product.disposed)
		})
	}
}

func Test_Named_service_instance_is_cached_and_disposed_according_to_lifetime(t *testing.T) {

	cases := []struct {
		name     string
		scope    types.LifetimeScope
		cached   bool
		disposed int
	}{
		{name: "singleton", scope: types.LifetimeSingleton, cached: true, disposed: 1},
		{name: "scoped", scope: types.LifetimeScoped, cached: true, disposed: 1},
		{name: "transient", scope: types.LifetimeTransient, cached: false, disposed: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			// Arrange
			registry := registration.NewServiceRegistry()
			_ = features.RegisterNamed[*disposableProduct](registry,
				registration.NamedServiceRegistration("a", newDisposableProductFactory("a", nil), tc.scope))

			sut := resolving.NewResolver(registry)
			ctx := resolving.NewScopedContext(t.Context())
			byName, _ := resolving.ResolveRequiredService[func(string) (*disposableProduct, error)](ctx, sut)

			// Act
			first, firstErr := byName("a")
			second, secondErr := byName("a")
			byType, byTypeErr := resolving.ResolveRequiredService[*disposableProduct](ctx, sut)
			_ = resolving.DisposeScope(ctx)
			_ = sut.Shutdown(ctx)

			// Assert
			assert.NoError(t, firstErr)
			assert.NoError(t, secondErr)
			assert.NoError(t, byTypeErr)
			assert.Equal(t, tc.cached, first == second)
			assert.Equal(t, tc.cached, first == byType)
			assert.Equal(t, tc.disposed, first.disposed)
		})
	}
}

func Test_Named_services_sharing_activator_code_get_separate_instances(t *testing.T) {

	// Arrange
	registry := registration.NewServiceRegistry()
	_ = features.RegisterNamed[*disposableProduct](registry,
		registration.NamedServiceRegistration("a", newDisposableProductFactory("a", nil), types.LifetimeSingleton),
		registration.NamedServiceRegistration("b", newDisposableProductFactory("b", nil), types.LifetimeSingleton))

	sut := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	byName, _ := resolving.ResolveRequiredService[func(string) (*disposableProduct, error)](ctx, sut)

	// Act
	a, _ := byName("a")
	b, _ := byName("b")
	again, _ := byName("b")
	_ = sut.Shutdown(ctx)

	// Assert
	assert.Equal(t, "a", a.name)
	assert.Equal(t, "b", b.name)
	assert.Same(t, b, again)
	assert.Equal(t, 1, a.disposed)
	assert.Equal(t, 1, b.disposed)
}

func Test_Lazy_and_named_services_are_disposed_in_lifecycle_group_order(t *testing.T) {

	// Arrange
	log := make([]string, 0)
	registry := registration.NewServiceRegistry()
	registry.SetTeardownOrder("first", "second")

	_ = features.RegisterLazy[*disposableProduct](registration.InGroup(registry, "first"),
		newDisposableProductFactory("lazy", &log), types.LifetimeSingleton)

	// Both names share the activator code, so the second one is covered by a private registration.
	_ = features.RegisterNamed[*disposableProduct](registration.InGroup(registry, "second"),
		registration.NamedServiceRegistration("a", newDisposableProductFactory("a", &log), types.LifetimeSingleton),
		registration.NamedServiceRegistration("b", newDisposableProductFactory("b", &log), types.LifetimeSingleton))

	sut := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	lazy, _ := resolving.ResolveRequiredService[features.Lazy[*disposableProduct]](ctx, sut)
	byName, _ := resolving.ResolveRequiredService[func(string) (*disposableProduct, error)](ctx, sut)
	lazy.Value(ctx)
	_, _ = byName("a")
	_, _ = byName("b")

	// Act
	err := sut.Shutdown(ctx)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{"lazy", "b", "a"}, log)
}
