package llm

import "context"

// ModelFunc adapts a host provider to query.ModelCaller without requiring the
// provider to manage channels. Emit applies backpressure and stops on context
// cancellation. The function must honor ctx, return after its final event and
// never retain emit. Emit EventAssistant with completed APIMessage blocks,
// unique response IDs and usage; optional EventStream carries live previews.
type ModelFunc func(ctx context.Context, request *Request, emit func(Event) error) error

func (f ModelFunc) CallStream(ctx context.Context, request *Request) (<-chan Event, <-chan error) {
	events, errs := make(chan Event), make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errs)
		err := ctx.Err()
		if err == nil {
			err = f(ctx, request, func(event Event) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				select {
				case events <- event:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		errs <- err
	}()
	return events, errs
}
