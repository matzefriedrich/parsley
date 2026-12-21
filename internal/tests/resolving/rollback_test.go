package resolving

import (
	"context"
	"errors"
	"testing"

	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/resolving"
	"github.com/matzefriedrich/parsley/pkg/types"
	"github.com/stretchr/testify/assert"
)

var (
	errActivation = errors.New("activation failed")
	errTeardown   = errors.New("teardown failed")
)

type rollbackLog struct {
	disposed []string
}

type rollbackService struct {
	name string
	log  *rollbackLog
	err  error
}

func (s *rollbackService) Dispose(_ context.Context) error {
	s.log.disposed = append(s.log.disposed, s.name)
	return s.err
}

type rollbackConfig struct{ rollbackService }
type rollbackDatabase struct{ rollbackService }
type rollbackServer struct{}
type rollbackPlain struct{}

func registerRollbackChain(registry types.ServiceRegistry, log *rollbackLog, teardownErr error) {
	_ = registration.RegisterSingleton(registry, func() *rollbackConfig {
		return &rollbackConfig{rollbackService{name: "config", log: log}}
	})
	_ = registration.RegisterSingleton(registry, func(_ *rollbackConfig) *rollbackDatabase {
		return &rollbackDatabase{rollbackService{name: "database", log: log, err: teardownErr}}
	})
}

func Test_Resolver_Resolve_failure_disposes_constructed_singletons_in_reverse_order(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, nil)
	_ = registration.RegisterSingleton(registry, func() *rollbackPlain { return &rollbackPlain{} })
	_ = registration.RegisterSingleton(registry, func(_ *rollbackDatabase, _ *rollbackPlain) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)
	shutdownErr := r.Shutdown(ctx)

	// Assert
	assert.ErrorIs(t, err, errActivation)
	assert.NoError(t, shutdownErr)
	assert.Equal(t, []string{"database", "config"}, log.disposed)
}

func Test_Resolver_Resolve_failure_keeps_previously_resolved_singletons(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, nil)
	_ = registration.RegisterSingleton(registry, func(_ *rollbackDatabase) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	config, _ := resolving.ResolveRequiredService[*rollbackConfig](ctx, r)

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)
	afterFailure, _ := resolving.ResolveRequiredService[*rollbackConfig](ctx, r)

	// Assert
	assert.Error(t, err)
	assert.Equal(t, []string{"database"}, log.disposed)
	assert.Same(t, config, afterFailure)
}

func Test_Resolver_Resolve_failure_constructs_new_instances_on_retry(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, nil)
	attempts := 0
	_ = registration.RegisterSingleton(registry, func(_ *rollbackDatabase) (*rollbackServer, error) {
		attempts++
		if attempts == 1 {
			return nil, errActivation
		}
		return &rollbackServer{}, nil
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	_, _ = resolving.ResolveRequiredService[*rollbackServer](ctx, r)

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)
	_ = r.Shutdown(ctx)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{"database", "config", "database", "config"}, log.disposed)
}

func Test_Resolver_Resolve_failure_reports_disposal_errors(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, errTeardown)
	_ = registration.RegisterSingleton(registry, func(_ *rollbackDatabase) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)

	// Assert
	assert.ErrorIs(t, err, errActivation)
	assert.ErrorIs(t, err, errTeardown)
	assert.Equal(t, []string{"database", "config"}, log.disposed)
}

func Test_Resolver_Resolve_failure_disposes_dependent_scoped_services_first(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	_ = registration.RegisterSingleton(registry, func() *rollbackConfig {
		return &rollbackConfig{rollbackService{name: "config", log: log}}
	})
	_ = registration.RegisterScoped(registry, func(_ *rollbackConfig) *rollbackDatabase {
		return &rollbackDatabase{rollbackService{name: "session", log: log}}
	})
	_ = registration.RegisterSingleton(registry, func(_ *rollbackDatabase) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)
	_ = resolving.DisposeScope(ctx)

	// Assert
	assert.Error(t, err)
	assert.Equal(t, []string{"session", "config"}, log.disposed)
}

func Test_Resolver_Resolve_failure_does_not_dispose_provided_instances(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	_ = registration.RegisterInstance(registry, &rollbackConfig{rollbackService{name: "config", log: log}})
	_ = registration.RegisterSingleton(registry, func(_ *rollbackConfig) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)

	// Assert
	assert.Error(t, err)
	assert.Empty(t, log.disposed)
}

func Test_Resolver_Resolve_failure_keeps_singletons_used_by_another_resolution(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, nil)

	var r types.Resolver
	_ = registration.RegisterSingleton(registry, func(ctx context.Context, _ *rollbackDatabase) (*rollbackServer, error) {
		_, _ = resolving.ResolveRequiredService[*rollbackDatabase](ctx, r)
		return nil, errActivation
	})

	r = resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)

	// Assert
	assert.Error(t, err)
	assert.Empty(t, log.disposed)
}

func Test_Resolver_Resolve_failure_disposes_singletons_of_earlier_registrations_of_the_same_call(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	_ = registration.RegisterSingleton(registry, func() types.Disposable {
		return &rollbackService{name: "first", log: log}
	})
	_ = registration.RegisterSingleton(registry, func() (types.Disposable, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())

	// Act
	_, err := resolving.ResolveRequiredServices[types.Disposable](ctx, r)

	// Assert
	assert.ErrorIs(t, err, errActivation)
	assert.Equal(t, []string{"first"}, log.disposed)
}

func Test_Resolver_Resolve_failure_does_not_dispose_an_instance_held_by_another_registration(t *testing.T) {

	// Arrange
	log := &rollbackLog{}
	registry := registration.NewServiceRegistry()
	registerRollbackChain(registry, log, nil)
	_ = registration.RegisterSingleton(registry, func(database *rollbackDatabase) types.Disposable {
		return database
	})
	_ = registration.RegisterSingleton(registry, func(_ types.Disposable) (*rollbackServer, error) {
		return nil, errActivation
	})

	r := resolving.NewResolver(registry)
	ctx := resolving.NewScopedContext(t.Context())
	_, _ = resolving.ResolveRequiredService[*rollbackDatabase](ctx, r)

	// Act
	_, err := resolving.ResolveRequiredService[*rollbackServer](ctx, r)

	// Assert
	assert.Error(t, err)
	assert.Empty(t, log.disposed)
}
