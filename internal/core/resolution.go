package core

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/matzefriedrich/parsley/pkg/types"
)

// providedInstanceRegistration is implemented by registrations that hand out an instance created by the caller.
type providedInstanceRegistration interface {
	IsProvidedInstance() bool
}

// Resolution records the singleton and scoped instances constructed by a single resolve operation, so that they can be
// disposed if the operation fails.
type Resolution struct {
	created      []createdInstance
	dependencies map[uint64][]uint64
}

type createdInstance struct {
	bag *InstanceBag
	ref *instanceRef
}

// NewResolution creates an empty Resolution.
func NewResolution() *Resolution {
	return &Resolution{dependencies: make(map[uint64][]uint64)}
}

// AddDependency records that the consumer registration requires the dependency registration.
func (r *Resolution) AddDependency(consumer types.ServiceRegistration, dependency types.ServiceRegistration) {
	r.dependencies[consumer.Id()] = append(r.dependencies[consumer.Id()], dependency.Id())
}

func (r *Resolution) record(bag *InstanceBag, ref *instanceRef, registration types.ServiceRegistration) {
	provided, ok := registration.(providedInstanceRegistration)
	if ok && provided.IsProvidedInstance() {
		return
	}
	r.created = append(r.created, createdInstance{bag: bag, ref: ref})
}

// Commit completes a successful resolve operation. The cached instances keep referring to the Resolution, so it releases
// its records to not keep scopes alive for as long as a singleton exists.
func (r *Resolution) Commit() {
	r.created = nil
	r.dependencies = nil
}

// Rollback evicts and disposes the singleton instances constructed by the resolve operation, along with the scoped
// instances that depend on them. Instances used by another resolve operation in the meantime are kept, together with
// their dependencies. Scoped instances are disposed before singleton instances.
func (r *Resolution) Rollback(ctx context.Context) error {
	var errs []error
	for _, batch := range r.evict() {
		errs = append(errs, disposeRefs(ctx, batch)...)
	}
	r.Commit()
	return errors.Join(errs...)
}

// evict removes the instances to be rolled back from their bags and returns them in disposal order, one batch per bag.
func (r *Resolution) evict() [][]*instanceRef {
	bags := r.involvedBags()
	for _, bag := range bags {
		bag.mu.Lock()
		defer bag.mu.Unlock()
	}

	rolledBack := r.selectRolledBack()
	batches := make([][]*instanceRef, 0, len(bags))
	for _, bag := range slices.Backward(bags) {
		batches = append(batches, bag.remove(rolledBack))
	}
	return batches
}

// involvedBags returns the bags holding created instances, singleton bags first. Locking them in this order prevents
// concurrent rollbacks from deadlocking.
func (r *Resolution) involvedBags() []*InstanceBag {
	bags := make([]*InstanceBag, 0)
	for _, scope := range []types.LifetimeScope{types.LifetimeSingleton, types.LifetimeScoped} {
		for _, created := range r.created {
			if created.bag.scope == scope && !slices.Contains(bags, created.bag) {
				bags = append(bags, created.bag)
			}
		}
	}
	return bags
}

// selectRolledBack determines which of the created instances have to be rolled back.
func (r *Resolution) selectRolledBack() map[*instanceRef]bool {
	kept := r.keptIds()
	singletons := r.singletonIdsExcept(kept)

	selected := make(map[*instanceRef]bool)
	for _, created := range r.created {
		id := created.ref.id
		if !kept[id] && (singletons[id] || r.dependsOnAny(id, singletons)) {
			selected[created.ref] = true
		}
	}
	return selected
}

// keptIds returns the ids of the shared instances and of their dependencies.
func (r *Resolution) keptIds() map[uint64]bool {
	kept := make(map[uint64]bool)
	for _, created := range r.created {
		if created.ref.shared {
			r.keepWithDependencies(created.ref.id, kept)
		}
	}
	return kept
}

func (r *Resolution) singletonIdsExcept(kept map[uint64]bool) map[uint64]bool {
	singletons := make(map[uint64]bool)
	for _, created := range r.created {
		if created.bag.scope == types.LifetimeSingleton && !kept[created.ref.id] {
			singletons[created.ref.id] = true
		}
	}
	return singletons
}

func (r *Resolution) keepWithDependencies(id uint64, kept map[uint64]bool) {
	if kept[id] {
		return
	}
	kept[id] = true
	for _, dependency := range r.dependencies[id] {
		r.keepWithDependencies(dependency, kept)
	}
}

func (r *Resolution) dependsOnAny(id uint64, targets map[uint64]bool) bool {
	return slices.ContainsFunc(r.dependencies[id], func(dependency uint64) bool {
		return targets[dependency] || r.dependsOnAny(dependency, targets)
	})
}

// remove evicts the selected refs from the bag, which must be locked by the caller, and returns the disposable ones in
// disposal order. Instances that remain tracked by another registration are not returned.
func (b *InstanceBag) remove(selected map[*instanceRef]bool) []*instanceRef {
	removed := make([]*instanceRef, 0)
	remaining := make([]*instanceRef, 0, len(b.disposables))
	for _, ref := range b.disposables {
		if selected[ref] {
			removed = append(removed, ref)
			continue
		}
		remaining = append(remaining, ref)
	}
	b.disposables = remaining
	b.forget(selected)

	order := disposalOrder(b.teardownOrder, removed)
	return withoutTrackedInstances(order, remaining)
}

// forget removes the selected refs from the cache, unless they have been replaced in the meantime.
func (b *InstanceBag) forget(selected map[*instanceRef]bool) {
	for ref := range selected {
		if b.refs[ref.id] == ref {
			delete(b.refs, ref.id)
			delete(b.instances, ref.id)
		}
	}
}

// withoutTrackedInstances drops the refs whose instance is held by one of the tracked refs or by an earlier ref.
func withoutTrackedInstances(refs []*instanceRef, tracked []*instanceRef) []*instanceRef {
	seen := slices.Clone(tracked)
	return slices.DeleteFunc(refs, func(ref *instanceRef) bool {
		duplicate := slices.ContainsFunc(seen, func(other *instanceRef) bool {
			return isSameInstance(ref.instance, other.instance)
		})
		seen = append(seen, ref)
		return duplicate
	})
}

func isSameInstance(first any, second any) bool {
	instanceType := reflect.TypeOf(first)
	return instanceType == reflect.TypeOf(second) && instanceType.Comparable() && first == second
}
