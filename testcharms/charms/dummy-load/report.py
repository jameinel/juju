#!/usr/bin/env python3
"""Summarise one run from the events.tsv written by dispatch.

Each line of events.tsv has six tab-separated fields:

    time, source (hook or action), event, run, remaining, sent

Hop latency is the time a step was received minus the sender's `sent`
stamp. The sender takes the stamp after its delay, so latency covers the
rest of the sending hook, its commit, delivery and the start of the
receiving hook. It assumes the units' clocks agree.
"""

import collections
import statistics
import subprocess
import sys

Event = collections.namedtuple(
    "Event", ["time", "source", "event", "run", "remaining", "sent"])


def main():
    events_path = sys.argv[1]
    run = sys.argv[2]
    # Only known for the unit's current run.
    state = sys.argv[3] if len(sys.argv) > 3 else ""

    events = read_events(events_path)
    summary = {"run": run or "none"}
    if state:
        summary["state"] = state

    run_indexes = [i for i, e in enumerate(events) if run and e.run == run]
    if not run_indexes:
        action_set(summary)
        return

    run_events = [events[i] for i in run_indexes]

    # dispatch logs "dispatched" before it knows the run, so the window
    # begins at the dispatch of the first hook that saw the run.
    window_start = run_indexes[0]
    while window_start > 0 and events[window_start].event != "dispatched":
        window_start -= 1
    first_time = float(events[window_start].time)
    last_time = float(run_events[-1].time)
    summary["duration-s"] = f"{last_time - first_time:.3f}"

    event_counts = collections.Counter(e.event for e in run_events)
    for event, count in event_counts.items():
        summary[f"events.{event}"] = count

    # Count every hook in the window, including hooks without a step.
    hook_counts = collections.Counter()
    for e in events:
        if e.event == "dispatched" and first_time <= float(e.time) <= last_time:
            hook_counts[e.source] += 1
    for source, count in hook_counts.items():
        summary[f"hooks.{source}"] = count

    latencies_ms = []
    for e in run_events:
        if e.event == "received" and e.sent:
            latencies_ms.append((float(e.time) - float(e.sent)) * 1000)
    if latencies_ms:
        latencies_ms.sort()
        summary["latency-ms.count"] = len(latencies_ms)
        summary["latency-ms.min"] = f"{latencies_ms[0]:.1f}"
        summary["latency-ms.mean"] = f"{statistics.fmean(latencies_ms):.1f}"
        summary["latency-ms.p50"] = f"{percentile(latencies_ms, 50):.1f}"
        summary["latency-ms.p95"] = f"{percentile(latencies_ms, 95):.1f}"
        summary["latency-ms.max"] = f"{latencies_ms[-1]:.1f}"

    action_set(summary)


def read_events(path):
    events = []
    with open(path) as f:
        for line in f:
            fields = line.rstrip("\n").split("\t")
            events.append(Event(*fields))
    return events


def percentile(sorted_values, percent):
    """Return the nearest-rank percentile of an already sorted list."""
    index = round(percent / 100 * (len(sorted_values) - 1))
    return sorted_values[index]


def action_set(values):
    args = [f"{key}={value}" for key, value in values.items()]
    subprocess.run(["action-set"] + args, check=True)


if __name__ == "__main__":
    main()
