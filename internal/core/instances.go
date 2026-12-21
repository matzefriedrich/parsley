package core

import (
	"context"
	"slices"
	"sync"

	"github.com/matzefriedrich/parsley/pkg/types"
)

type InstanceBag struct {
	parent        *InstanceBag
	instances     map[uint64]any
	refs          map[uint64]*instanceRef
	disposables   []*instanceRef
	scope         types.LifetimeScope
	teardownOrder []string
	mu            sync.Mutex
}

// instanceRef tracks a cached singleton or scoped instance.
type instanceRef struct {
	id       uint64
	group    string
	instance any
	owner    *Resolution // the resolve operation that constructed the instance
	shared   bool        // set once any other resolve operation has used the instance
	disposed bool
}

type ContextKey string

const (
	ParsleyContext ContextKey = "__parsley"
)

// NewGlobalInstanceBag Creates a new InstanceBag object with global scope.
func NewGlobalInstanceBag(teardownOrder []string) *InstanceBag {
	return &InstanceBag{
		instances:     make(map[uint64]any),
		refs:          make(map[uint64]*instanceRef),
		disposables:   make([]*instanceRef, 0),
		scope:         types.LifetimeSingleton,
		teardownOrder: copyTeardownOrder(teardownOrder),
	}
}

// NewInstancesBag Creates a new InstanceBag object.
func NewInstancesBag(parent *InstanceBag, scope types.LifetimeScope, teardownOrder []string) *InstanceBag {
	return &InstanceBag{
		parent:        parent,
		scope:         scope,
		instances:     make(map[uint64]any),
		refs:          make(map[uint64]*instanceRef),
		disposables:   make([]*instanceRef, 0),
		teardownOrder: copyTeardownOrder(teardownOrder),
	}
}

func copyTeardownOrder(order []string) []string {
	copied := make([]string, len(order))
	copy(copied, order)
	return copied
}

// NormalizeTeardownOrder strips empty group names and removes duplicates, keeping each group at its first occurrence
// position. Teardown orders are normalized at the point they are declared so that the disposal logic can rely on
// well-formed input.
func NormalizeTeardownOrder(groups []string) []string {
	order := make([]string, 0, len(groups))
	seen := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		if group == "" {
			continue
		}
		if _, exists := seen[group]; exists {
			continue
		}
		seen[group] = struct{}{}
		order = append(order, group)
	}
	return order
}

// TryResolveInstance attempts to locate an instance of a service identified by the given registration. The bag, its
// parent, and the scope of the context are searched in that order. Finding an instance constructed by a different
// resolve operation marks it as shared, which excludes it from that operation's rollback.
func (b *InstanceBag) TryResolveInstance(ctx context.Context, registration types.ServiceRegistration, resolution *Resolution) (any, bool) {
	id := registration.Id()
	scoped, _ := ctx.Value(ParsleyContext).(*InstanceBag)
	for _, bag := range []*InstanceBag{b, b.parent, scoped} {
		if bag == nil {
			continue
		}
		if instance, found := bag.lookup(id, resolution); found {
			return instance, true
		}
	}
	return nil, false
}

func (b *InstanceBag) lookup(id uint64, resolution *Resolution) (any, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	instance, found := b.instances[id]
	if ref, tracked := b.refs[id]; tracked && ref.owner != resolution {
		ref.shared = true
	}
	return instance, found
}

// KeepInstance stores an instance of a service based on the service's lifetime scope. Singleton instances are stored
// at the appropriate singleton level in the hierarchy. Scoped instances are stored in the context-specified scope.
// Transient instances are stored in the current instance bag. Singleton and scoped instances are recorded with the
// given resolve operation, so that they can be rolled back if the operation fails.
func (b *InstanceBag) KeepInstance(ctx context.Context, registration types.ServiceRegistration, instance any, resolution *Resolution) {
	switch registration.LifetimeScope() {
	case types.LifetimeSingleton:
		if b.scope == types.LifetimeSingleton {
			b.track(registration, instance, resolution)
		} else if b.parent != nil {
			b.parent.KeepInstance(ctx, registration, instance, resolution)
		}
	case types.LifetimeScoped:
		scoped, hasParsleyContext := ctx.Value(ParsleyContext).(*InstanceBag)
		if hasParsleyContext {
			scoped.track(registration, instance, resolution)
		}
	case types.LifetimeTransient:
		fallthrough
	default:
		b.mu.Lock()
		b.instances[registration.Id()] = instance
		b.mu.Unlock()
	}
}

func (b *InstanceBag) track(registration types.ServiceRegistration, instance any, resolution *Resolution) {
	ref := &instanceRef{
		id:       registration.Id(),
		group:    registration.LifecycleGroup(),
		instance: instance,
		owner:    resolution,
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.instances[ref.id] = instance
	b.refs[ref.id] = ref
	if _, ok := instance.(types.Disposable); ok {
		b.disposables = append(b.disposables, ref)
	}
	resolution.record(b, ref, registration)
}

// Dispose disposes the tracked disposable instances. When a teardown order is declared, instances are disposed group
// by group in that order, with instances within a group disposed in reverse resolution order; instances whose group is
// not listed are treated as part of the DefaultLifecycleGroup and are disposed at the "default" position (its declared
// position, or last when "default" is not listed). Without a declared order, all disposables are disposed in reverse
// resolution order.
func (b *InstanceBag) Dispose(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	errs := disposeRefs(ctx, disposalOrder(b.teardownOrder, b.disposables))
	if len(errs) > 0 {
		return types.NewResolverError("failed to dispose one or more services", types.WithAggregatedCause(errs...))
	}
	return nil
}

func disposeRefs(ctx context.Context, refs []*instanceRef) []error {
	var errs []error
	for _, ref := range refs {
		if ref.disposed {
			continue
		}
		if disposable, ok := ref.instance.(types.Disposable); ok {
			if err := disposable.Dispose(ctx); err != nil {
				errs = append(errs, err)
			}
			ref.disposed = true
		}
	}
	return errs
}

// disposalOrder computes the disposal order over the given disposables, assuming teardownOrder is normalized (see
// NormalizeTeardownOrder). Without a declared teardown order the disposables are returned in reverse resolution order
// (the default behaviour). With a declared order, each listed group is visited once in declaration order and its
// members are appended in reverse resolution order; a "default" pass collects explicit DefaultLifecycleGroup members
// together with members of any group not listed in the order, and is placed at the "default" position (its declared
// position, or last when "default" is not listed).
func disposalOrder(teardownOrder []string, disposables []*instanceRef) []*instanceRef {
	if len(teardownOrder) == 0 {
		order := make([]*instanceRef, 0, len(disposables))
		for i := len(disposables) - 1; i >= 0; i-- {
			order = append(order, disposables[i])
		}
		return order
	}
	sequence := append([]string(nil), teardownOrder...)
	if needsDefaultPass(disposables, sequence) {
		sequence = append(sequence, types.DefaultLifecycleGroup)
	}
	order := make([]*instanceRef, 0, len(disposables))
	for _, group := range sequence {
		for i := len(disposables) - 1; i >= 0; i-- {
			ref := disposables[i]
			if matchesGroup(ref, group, sequence) {
				order = append(order, ref)
			}
		}
	}
	return order
}

// matchesGroup reports whether the given disposable ref is disposed during the pass for group: explicit members of
// the group, or — during the "default" pass — members of the explicit DefaultLifecycleGroup and of any unlisted group.
func matchesGroup(ref *instanceRef, group string, sequence []string) bool {
	if group == types.DefaultLifecycleGroup {
		return isDefaultMatch(ref.group, sequence)
	}
	return ref.group == group
}

// isDefaultMatch reports whether the given group is handled by the "default" pass: the explicit
// DefaultLifecycleGroup or any group not listed in the declared teardown order.
func isDefaultMatch(group string, sequence []string) bool {
	if group == "" {
		group = types.DefaultLifecycleGroup
	}
	if group == types.DefaultLifecycleGroup {
		return true
	}
	return !slices.Contains(sequence, group)
}

// needsDefaultPass reports whether a "default" pass has to be appended to the disposal sequence: a ref whose group is
// handled by the "default" pass exists while "default" is not yet part of the sequence.
func needsDefaultPass(disposables []*instanceRef, sequence []string) bool {
	if slices.Contains(sequence, types.DefaultLifecycleGroup) {
		return false
	}
	for _, ref := range disposables {
		if isDefaultMatch(ref.group, sequence) {
			return true
		}
	}
	return false
}
