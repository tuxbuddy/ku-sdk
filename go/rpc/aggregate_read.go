package rpc

import (
	"context"
	"crypto/sha256"
	"time"
)

// Keys live only while a read is in flight. Namespace, targets and reader are
// immutable per observer. Never share across a credential or identity rotation.
type aggregateKey struct {
	cluster, clusterName, name, resource string
	identity                             [sha256.Size]byte
}
type aggregateRead struct {
	waiters int
	done    chan struct{}
	stop    context.CancelFunc
	page    *ListK8sObjectsResp
	err     error
}

func (o *DeploymentObserver) readAggregate(ctx context.Context, scope DeploymentScope, token boundToken, name, resource string) (*ListK8sObjectsResp, bool, error) {
	key := aggregateKey{scope.ClusterID, scope.ClusterName, name, resource, sha256.Sum256([]byte(token))}
	limit := o.timeout
	if limit == 0 {
		limit = 6 * time.Second
	}
	if o.separate {
		if err := o.acquire(ctx); err != nil {
			return nil, false, err
		}
		defer o.release()
		callCtx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		page, err := o.requestAggregate(callCtx, key, token)
		return page, false, err
	}
	o.mu.Lock()
	read, shared := o.inflight[key]
	if !shared {
		if err := o.acquire(ctx); err != nil {
			o.mu.Unlock()
			return nil, false, err
		}
		// Each participant owns its cancellation. Detach the shared transport from
		// the first waiter, then bound it by the RPC limit and the last waiter.
		callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
		read = &aggregateRead{done: make(chan struct{}), stop: cancel}
		if o.inflight == nil {
			o.inflight = make(map[aggregateKey]*aggregateRead)
		}
		o.inflight[key] = read
		go func() {
			defer cancel()
			page, err := o.requestAggregate(callCtx, key, token)
			o.mu.Lock()
			if o.inflight[key] == read {
				delete(o.inflight, key)
			}
			o.release()
			read.page, read.err = page, err
			close(read.done)
			o.mu.Unlock()
		}()
	}
	read.waiters++
	o.mu.Unlock()
	select {
	case <-ctx.Done():
		o.mu.Lock()
		read.waiters--
		if read.waiters == 0 && o.inflight[key] == read {
			delete(o.inflight, key)
			read.stop()
		}
		o.mu.Unlock()
		return nil, shared, ctx.Err()
	case <-read.done:
		if err := ctx.Err(); err != nil {
			return nil, shared, err
		}
		return read.page, shared, read.err
	}
}

func (o *DeploymentObserver) requestAggregate(ctx context.Context, key aggregateKey, token boundToken) (*ListK8sObjectsResp, error) {
	resource, group, page, size := key.resource, "apps", int64(1), int64(1)
	result, err := o.reader.ListK8sObjects(context.WithValue(ctx, credentialKey{}, token), &ListK8sObjectsReq{
		ClusterId: &key.cluster, ApiGroup: &group, Resource: &resource, Name: &key.name, PageNum: &page, PageSize: &size,
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, Classify(err)
	}
	return result, nil
}
