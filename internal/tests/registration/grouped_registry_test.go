package registration

import (
	"testing"

	"github.com/matzefriedrich/parsley/pkg/features"
	"github.com/matzefriedrich/parsley/pkg/registration"
	"github.com/matzefriedrich/parsley/pkg/types"
	"github.com/stretchr/testify/assert"
)

const infrastructureGroup = "infrastructure"

func registeredGroups(t *testing.T, registry types.ServiceRegistry) []string {
	registrations, err := registry.GetServiceRegistrations()
	assert.NoError(t, err)
	groups := make([]string, 0, len(registrations))
	for _, next := range registrations {
		groups = append(groups, next.LifecycleGroup())
	}
	return groups
}

func Test_InGroup_assigns_the_group_to_registrations_of_existing_register_functions(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup)

	// Act
	err := registration.RegisterSingleton(sut, newGroupableService)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{infrastructureGroup}, registeredGroups(t, registry))
}

func Test_InGroup_assigns_the_group_to_lazy_service_registrations(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup)

	// Act
	err := features.RegisterLazy[*groupableService](sut, newGroupableService, types.LifetimeSingleton)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{infrastructureGroup}, registeredGroups(t, registry))
}

func Test_InGroup_assigns_the_group_to_named_service_registrations(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup)
	named := func() (string, any, types.LifetimeScope) {
		return "first", newGroupableService, types.LifetimeSingleton
	}

	// Act
	err := features.RegisterNamed[*groupableService](sut, named)

	// Assert
	assert.NoError(t, err)
	groups := registeredGroups(t, registry)
	assert.NotEmpty(t, groups)
	assert.NotContains(t, groups, types.DefaultLifecycleGroup)
}

func Test_InGroup_assigns_the_group_to_module_registrations(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup)
	module := func(r types.ServiceRegistry) error {
		return registration.RegisterSingleton(r, newGroupableService)
	}

	// Act
	err := sut.RegisterModuleIf(true, module)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{infrastructureGroup}, registeredGroups(t, registry))
}

func Test_InGroup_assigns_the_group_to_registrations_of_a_scope(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup).CreateScope()

	// Act
	err := registration.RegisterSingleton(sut, newGroupableService)

	// Assert
	assert.NoError(t, err)
	assert.Equal(t, []string{infrastructureGroup}, registeredGroups(t, sut))
}

func Test_InGroup_rejects_a_different_lifecycle_group(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, infrastructureGroup)

	// Act
	err := registration.RegisterSingletonWithOptions(sut, newGroupableService, types.InLifecycleGroup("transport"))

	// Assert
	assert.ErrorIs(t, err, types.ErrMultipleLifecycleGroups)
}

func Test_InGroup_with_empty_group_name_returns_error_on_registration(t *testing.T) {
	// Arrange
	registry := registration.NewServiceRegistry()
	sut := registration.InGroup(registry, "")

	// Act
	err := registration.RegisterSingleton(sut, newGroupableService)

	// Assert
	assert.ErrorIs(t, err, types.ErrEmptyLifecycleGroupName)
}
