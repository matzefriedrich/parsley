package registration

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/matzefriedrich/parsley/internal/core"
	"github.com/matzefriedrich/parsley/pkg/types"
)

type serviceRegistration struct {
	id                  uint64
	serviceType         typeInfo
	activatorFunc       reflect.Value
	parameters          []typeInfo
	lifetimeScope       types.LifetimeScope
	lifecycleGroup      string
	hasErrorReturn      bool
	hasContextParameter bool
	providedInstance    bool
}

type typeInfo struct {
	t    types.ServiceType
	name string
}

func newTypeInfo(t types.ServiceType) typeInfo {
	return typeInfo{
		t:    t,
		name: t.Name(),
	}
}

// InvokeActivator calls the activator function stored in the service registration with the provided parameters.
func (s *serviceRegistration) InvokeActivator(ctx context.Context, params ...interface{}) (interface{}, error) {
	var values []reflect.Value
	offset := 0
	if s.hasContextParameter {
		offset = 1
	}
	values = make([]reflect.Value, len(params)+offset)
	if s.hasContextParameter {
		values[0] = reflect.ValueOf(ctx)
	}
	for i, p := range params {
		values[i+offset] = reflect.ValueOf(p)
	}
	result := s.activatorFunc.Call(values)
	if s.hasErrorReturn {
		if len(result) != 2 {
			return nil, fmt.Errorf("activator function returned %d values, expected 2", len(result))
		}
		errValue := result[1].Interface()
		if errValue != nil {
			activationErr := errValue.(error)
			return nil, fmt.Errorf("service activation failed: %w", activationErr)
		}
	} else {
		if len(result) != 1 {
			return nil, fmt.Errorf("activator function returned %d values, expected 1", len(result))
		}
	}
	serviceInstance := result[0]
	return serviceInstance.Interface(), nil
}

// Id Returns the unique identifier of this service registration.
func (s *serviceRegistration) Id() uint64 {
	return s.id
}

// SetId sets the unique identifier for the service registration. Returns an error if the id is already set.
func (s *serviceRegistration) SetId(id uint64) error {
	if s.id != 0 {
		return errors.New("the id cannot be changed once set")
	}
	s.id = id
	return nil
}

// IsSame Returns true, if the current instance equals the given service registration instance.
func (s *serviceRegistration) IsSame(other types.ServiceRegistration) bool {
	sr, ok := other.(*serviceRegistration)
	if ok {
		serviceType := sr.serviceType.t
		reflectedType := serviceType.ReflectedType()
		switch reflectedType.Kind() {
		case reflect.Func:
			return false
		}
		return s.activatorFunc.Pointer() == sr.activatorFunc.Pointer()
	}
	return false
}

// LifecycleGroup returns the lifecycle group this service registration belongs to. Services registered without an
// explicit group belong to the DefaultLifecycleGroup.
func (s *serviceRegistration) LifecycleGroup() string {
	if s.lifecycleGroup == "" {
		return types.DefaultLifecycleGroup
	}
	return s.lifecycleGroup
}

// IsProvidedInstance reports whether the registration hands out an instance created by the caller.
func (s *serviceRegistration) IsProvidedInstance() bool {
	return s.providedInstance
}

// LifetimeScope returns the lifetime scope of the service registration.
func (s *serviceRegistration) LifetimeScope() types.LifetimeScope {
	return s.lifetimeScope
}

// RequiredServiceTypes returns a slice of ServiceType representing the service dependencies.
func (s *serviceRegistration) RequiredServiceTypes() []types.ServiceType {
	offset := 0
	if s.hasContextParameter {
		offset = 1
	}
	requiredTypes := make([]types.ServiceType, len(s.parameters)-offset)
	for i := offset; i < len(s.parameters); i++ {
		requiredTypes[i-offset] = s.parameters[i].t
	}
	return requiredTypes
}

// ServiceType returns the service type of the service registration.
func (s *serviceRegistration) ServiceType() types.ServiceType {
	return s.serviceType.t
}

// String returns a string representation of the service registration, including the typename and its activator parameter types.
func (s *serviceRegistration) String() string {

	buffer := strings.Builder{}
	parameterTypesNames := make([]string, 0)
	for _, parameterType := range s.parameters {
		parameterTypesNames = append(parameterTypesNames, parameterType.name)
	}

	_, _ = fmt.Fprintf(&buffer, "%s(%s)", s.serviceType.name, strings.Join(parameterTypesNames, ", "))
	return buffer.String()
}

// CreateServiceRegistration creates a service registration instance from the given activator function and lifetime scope.
func CreateServiceRegistration(activatorFunc any, lifetimeScope types.LifetimeScope) (types.ServiceRegistrationSetup, error) {
	return CreateServiceRegistrationWithOptions(activatorFunc, lifetimeScope)
}

// CreateServiceRegistrationWithOptions creates a service registration instance applying the given lifecycle options.
func CreateServiceRegistrationWithOptions(activatorFunc any, lifetimeScope types.LifetimeScope, options ...types.LifecycleOption) (types.ServiceRegistrationSetup, error) {
	lifecycleGroup, err := types.ApplyLifecycleOptions(options...)
	if err != nil {
		return nil, err
	}
	reg, err := createServiceRegistration(activatorFunc, lifetimeScope, lifecycleGroup)
	if err != nil {
		return nil, err
	}
	reg.providedInstance = types.IsProvidedInstance(options...)
	return reg, nil
}

func createServiceRegistration(activatorFunc any, lifetimeScope types.LifetimeScope, lifecycleGroup string) (*serviceRegistration, error) {
	value := reflect.ValueOf(activatorFunc)

	info, err := core.ReflectFunctionInfoFrom(value)
	if err != nil {
		return nil, types.NewRegistryError(types.ErrorRequiresFunctionValue, types.WithCause(err))
	}

	serviceType := info.ReturnType()
	switch serviceType.ReflectedType().Kind() {
	case reflect.Func:
		fallthrough
	case reflect.Pointer:
		fallthrough
	case reflect.Struct:
		fallthrough
	case reflect.Interface:
		requiredTypes := info.ParameterTypes()
		reg := newServiceRegistration(serviceType, lifetimeScope, value, requiredTypes...)
		reg.lifecycleGroup = lifecycleGroup
		reg.hasErrorReturn = info.HasErrorReturn()
		reg.hasContextParameter = info.ExpectsContextParameter()
		return reg, nil
	default:
		return nil, types.NewRegistryError(types.ErrorActivatorFunctionInvalidReturnType)
	}
}

func newServiceRegistration(serviceType types.ServiceType, scope types.LifetimeScope, activatorFunc reflect.Value, parameters ...types.ServiceType) *serviceRegistration {
	parameterTypeInfos := make([]typeInfo, len(parameters))
	for i, p := range parameters {
		parameterTypeInfos[i] = newTypeInfo(p)
	}
	return &serviceRegistration{
		serviceType:   newTypeInfo(serviceType),
		activatorFunc: activatorFunc,
		parameters:    parameterTypeInfos,
		lifetimeScope: scope,
	}
}

var _ types.ServiceRegistration = &serviceRegistration{}
var _ types.ServiceRegistrationSetup = &serviceRegistration{}
