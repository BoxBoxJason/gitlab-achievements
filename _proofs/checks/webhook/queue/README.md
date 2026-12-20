# The queue loses nothing it accepted, even while shutting down

**Verdict: holds.**

## Statements

- **QUEUE-1.** Every activity `Enqueue` accepts is evaluated once, as processed or failed, so `Accepted = Processed + Failed + Pending`.
- **QUEUE-2.** Once `Shutdown` returns nil, every activity `Enqueue` accepted has been evaluated, and `Enqueue` accepts no more.

Code: `Enqueue`, `send` and `Shutdown` in `internal/webhook/queue.go`; `work`, `drain` and `evaluate` in `queue_worker.go`.

## Proof

*QUEUE-1.*

- `send` counts an activity as accepted when the channel takes it.
- A channel delivers each item to one receiver.
- `evaluate` ends by counting the activity as processed or failed.

*QUEUE-2.*

- `send` holds `intake` shared from its check of `done` through its send. `Shutdown` closes `done`, then takes `intake` exclusively, which waits for every send already past the check. After that every `send` refuses, and `Shutdown` closes `sealed`.
- A worker that sees `sealed` closed runs `drain`, which evaluates what is queued until the channel is empty. Nothing is sent after `sealed` is closed, so an empty channel stays empty.
- The workers' context is only cancelled after `wg.Wait`, or once `Shutdown`'s context has expired, in which case `Shutdown` returns an error.

So when `Shutdown` returns nil, every worker has drained the channel. ∎

## Machine check

`proof_test.go` runs 60 random queues of 1 to 16 slots, 1 to 4 workers and 1 to 3 attempts, with a processor that fails some activities. Up to 8 producers enqueue batches while `Shutdown` runs. Once it returns, the check is that:

- nothing is pending and `Processed + Failed = Accepted`;
- the processor saw exactly the accepted activities;
- the counters stay put while producers keep calling `Enqueue`.
