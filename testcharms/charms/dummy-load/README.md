# dummy-load

A machine charm that generates a bounded stream of hooks between
applications. It stays idle until a `begin` action starts a run. Each unit
then relays the run's step to its `out` relations until a countdown or an
absolute deadline ends it.

## Topologies

Every application has an `out` endpoint and an `in` endpoint. Wire them
explicitly:

```bash
# Ping-pong between two applications.
juju deploy juju-qa-dummy-load a
juju deploy juju-qa-dummy-load b
juju integrate a:out b:in
juju integrate b:out a:in
```

```bash
# A ring: a -> b -> c -> a.
juju integrate a:out b:in
juju integrate b:out c:in
juju integrate c:out a:in
```

A chain has one run in flight at a time. To add load, deploy more chains
instead of beginning overlapping runs. Additional `out` relations fan a step
out deliberately; each unit forwards each step at most once, so fan-in only
adds hooks.

Single-unit applications are the intended layout. With more units, every
unit of the receiving application gets a hook from every unit of the
sending application, and each receiving unit forwards once.

## Running

```bash
juju run a/0 begin steps=1000 timeout=600
juju run a/0 report
juju run b/0 report
```

`steps` is the total number of countdown messages, including the first.
When the countdown reaches 0, a completion wave passes the final step once
around every reachable unit, so each shows `run <id> complete`. The wave
costs one extra message per unit and is not delayed.

`timeout` sets an absolute deadline carried with the run. No unit forwards
anything after it, so a run always stops by `begin` time plus `timeout`,
apart from hooks already running. Expiry is not passed along as a message;
each unit marks the run `expired` when a late step arrives or at its next
`update-status` hook (see the `update-status-hook-interval` model config).
`report` returns the run's `state` (`active`, `complete`, `halted` or
`expired`) without waiting for status.

Only one run is active at a time. `begin` fails while this unit's last run
is still active. `halt` ends the run at the unit it runs on, after which
that unit ignores the run's steps:

```bash
juju run a/0 halt
```

Halting one unit in a ring stops the run's steps at that unit; other units
show `expired` once the deadline passes. To end a run everywhere at once,
halt every unit:

```bash
for unit in a/0 b/0; do juju run "$unit" halt; done
```

Hooks already in flight still complete.

## Configuration

| Option | Default | Effect |
|---|---|---|
| `transport` | `relation` | `relation`: each step is a `relation-set`. `secret`: each step is a `secret-set` on a unit-owned secret granted to the relation. |
| `delay` | `0` | Seconds to wait before forwarding each step. |
| `jitter` | `0` | Wait a random time in `delay ± jitter` (minimum 0). |
| `payload-bytes` | `0` | Padding sent with each step. |
| `status-updates` | `edges` | `edges`: set status when a run begins, ends or is halted. `steps`: also on every forward. |

A ring cycle takes about `hops × (delay + Juju latency)`.

`transport` controls only how a unit sends; every unit accepts both, so you
can mix transports in one chain or change them during a run. With `secret`,
the first step publishes the secret URI with `relation-set`, because a
consumer only receives `secret-changed` after it has read the secret. Later
steps use `secret-set` alone. Consumers read with `--refresh`, and owners
remove obsolete revisions in `secret-remove`, so revisions do not
accumulate.

## Report

`report` summarises one run (default: the last run this unit saw):

- `state`: for the unit's last run, `active`, `complete`, `halted` or
  `expired`, computed when `report` runs.
- `events.*`: `begun`, received, forwarded and ignored steps by reason
  (`duplicate`, `expired`, `halted`), how the run ended here (`complete`,
  `halted` or `expired`), `final` for passing on the completion wave, and
  `pruned` secret revisions.
- `hooks.*`: every hook dispatched during the run window, including hooks
  that carried no step.
- `latency-ms.*`: hop latency from the sender's timestamp, taken after its
  delay, to the start of processing in the receiver. It includes the rest
  of the sending hook, its commit, delivery and hook scheduling. It assumes
  the units' clocks agree, such as LXD containers on one host.

Events are kept in `/var/lib/dummy-load/<unit>/events.tsv`.

## Design

The charm measures Juju, so it avoids adding work of its own on the hot
path:

- Hooks are plain bash in a single `dispatch` script. Each step makes only
  the hook-tool calls visible there, with no framework start-up or implicit
  calls. The `case` statement in `main` lists every hook and action the
  charm handles.
- Only the `report` action uses Python (standard library only), because it
  runs outside the measured workload.
- State and the event log are local files rather than `state-set`, so
  bookkeeping adds no controller writes.
- Status changes are controller writes, so by default they happen only at
  the edges of a run.
