/*
Copyright 2026 Sentry Kubernetes Operator Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package sentryapi

import "context"

// OperationPhase records durable progress around non-idempotent API mutations.
type OperationPhase string

const (
	OperationPlanned   OperationPhase = "Planned"
	OperationSubmitted OperationPhase = "Submitted"
	OperationVerified  OperationPhase = "Verified"
	OperationFailed    OperationPhase = "Failed"
)

// Operation deliberately stores only non-secret local identity and hashes.
type Operation struct {
	Key             string
	Kind            string
	LocalResource   string
	IdempotencyHash string
	Phase           OperationPhase
	Revision        int64
}

// OperationJournal is the persistence boundary used to recover uncertain mutations.
type OperationJournal interface {
	Load(ctx context.Context, key string) (Operation, bool, error)
	CompareAndSwap(ctx context.Context, previousRevision int64, next Operation) error
}

// OperationJournalCleaner is an optional extension used after the remote object
// associated with a verified create journal has been deleted. Submitted or
// otherwise uncertain operations must never be removed through this interface.
type OperationJournalCleaner interface {
	DeleteOperation(ctx context.Context, key string) error
}

// OperationJournalPruner removes obsolete verified journals while preserving
// the explicitly named current intents. Uncertain phases are always retained.
type OperationJournalPruner interface {
	PruneVerifiedOperations(ctx context.Context, keyPrefix string, keep []string) error
}

// OperationJournalSettledPruner removes verified and definitively failed journals after the
// caller has independently verified the current remote state and durably persisted its binding.
// Planned and submitted mutations are never settled because their remote outcome is uncertain.
type OperationJournalSettledPruner interface {
	PruneSettledOperations(ctx context.Context, keyPrefix string, keep []string) error
}

// OperationJournalLister is an optional protected-state maintenance extension. Callers must
// aggregate or compare these records in memory and must never expose keys, hashes, or revisions
// through public status, metrics, events, or logs.
type OperationJournalLister interface {
	ListOperations(ctx context.Context) ([]Operation, error)
}
