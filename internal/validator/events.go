package validator

import "github.com/cerera/core/events"

// Handle implements observer.Subscriber for node event bus wiring.
func (v *CoreValidator) Handle(ev events.Event) error {
	switch ev.Kind {
	case events.ChainReorged:
		return v.ReplayChain(ev.Blocks)
	case events.ChainHeadUpdated:
		return v.ApplyFinalizedBlock(ev.Block)
	default:
		return nil
	}
}
