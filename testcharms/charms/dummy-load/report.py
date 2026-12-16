#!/usr/bin/env python3
"""Summarise one run from the events.tsv written by dispatch.

Each line of events.tsv has six tab-separated fields:

    time, source (hook or action), event, run, remaining, sent

Hop latency is the time a step was received minus the sender's `sent`
stamp. The sender takes the stamp after its delay, so latency covers the
rest of the sending hook, its commit, delivery and the start of the
receiving hook. It assumes the units' clocks agree.
"""

import bisect
import collections
import json
import math
import os
import statistics
import subprocess
import sys
from decimal import Decimal
from pathlib import Path

Event = collections.namedtuple(
    "Event", ["time", "source", "event", "run", "remaining", "sent"])
LATENCY_BUCKETS_MS = (10, 25, 50, 100, 250, 500, 1000, 2000, 5000, 10000)


def main():
    events_path = sys.argv[1]
    run = sys.argv[2]
    # Only known for the unit's current run.
    state = sys.argv[3] if len(sys.argv) > 3 else ""
    window_start, window_end = sys.argv[4:6] if len(sys.argv) >= 6 else ("", "")

    events = read_events(events_path)
    summary = {"run": run or "none"}
    if state:
        summary["state"] = state
    if len(sys.argv) > 6 and sys.argv[6]:
        summary["deadline"] = sys.argv[6]
    run_events = [e for e in events if run and e.run == run]
    add_run_timing(summary, run_events)

    if window_start or window_end:
        try:
            start = float(window_start)
            end = float(window_end)
            if not (math.isfinite(start) and math.isfinite(end) and 0 < start < end):
                raise ValueError("invalid window")
        except ValueError:
            subprocess.run(
                ["action-fail", "supply window-start and window-end as increasing Unix seconds"],
                check=True,
            )
            return
        summarise_window(summary, events, run_events, start, end)
        return

    if not run_events:
        action_set(summary)
        return

    # dispatch logs "dispatched" before it knows the run, so the window
    # begins at the dispatch of the first hook that saw the run.
    window_start = events.index(run_events[0])
    while window_start > 0 and events[window_start].event != "dispatched":
        window_start -= 1
    first_time = float(events[window_start].time)
    last_time = float(run_events[-1].time)
    summary["duration-s"] = f"{last_time - first_time:.3f}"

    add_event_counts(summary, run_events)

    # Count every hook in the window, including hooks without a step.
    add_hook_counts(summary, (e for e in events if first_time <= float(e.time) <= last_time))

    latencies_ms = []
    for e in run_events:
        if e.event == "received" and e.sent:
            latencies_ms.append((float(e.time) - float(e.sent)) * 1000)
    add_latency_stats(summary, latencies_ms)
    action_set(summary)


def summarise_window(summary, events, run_events, start, end):
    in_window = [e for e in run_events if start <= float(e.time) < end]
    hops = [e for e in in_window if e.event == "received" and int(e.remaining) > 0]
    latencies_ms = [float((Decimal(e.time) - Decimal(e.sent)) * 1000) for e in hops]
    if any(not math.isfinite(latency) or latency < 0 for latency in latencies_ms):
        subprocess.run(["action-fail", "invalid hop latency; check unit clocks"], check=True)
        return

    summary.update({
        "window.start": start,
        "window.end": end,
        "duration-s": f"{end - start:.3f}",
        "hops": len(hops),
        "latency-ms.count": len(hops),
    })
    add_event_counts(summary, in_window)
    add_hook_counts(summary, (e for e in events if start <= float(e.time) < end))
    add_latency_stats(summary, latencies_ms)

    buckets = [0] * (len(LATENCY_BUCKETS_MS) + 1)
    for latency in latencies_ms:
        buckets[bisect.bisect_left(LATENCY_BUCKETS_MS, latency)] += 1
    for bound, count in zip(LATENCY_BUCKETS_MS, buckets):
        summary[f"latency-histogram-ms.le-{bound}"] = count
    summary["latency-histogram-ms.overflow"] = buckets[-1]

    if hops:
        summary["timing.first-in-window-hop"] = hops[0].time
        summary["timing.last-in-window-hop"] = hops[-1].time

    summary["provenance.juju-version"] = os.environ["JUJU_VERSION"]
    summary["provenance.charm"] = Path(os.environ["JUJU_CHARM_DIR"], ".juju-charm").read_text().strip()
    config = json.loads(subprocess.check_output(["config-get", "--all", "--format=json"]))
    for key, value in config.items():
        summary[f"provenance.config.{key}"] = value
    action_set(summary)


def add_run_timing(summary, run_events):
    schedule_seen = False
    for event in run_events:
        if event.event == "begun" or (event.event == "received" and int(event.remaining) > 0):
            summary.setdefault("timing.started", event.time)
        if event.event == "schedule-received":
            schedule_seen = True
            summary.setdefault("timing.schedule-received", event.time)
        elif event.event == "forwarded-slow" or (schedule_seen and event.event == "begun"):
            summary.setdefault("timing.first-slow-send", event.time)
        elif event.event == "forwarded-fast" and int(event.remaining) > 0:
            summary.setdefault("timing.first-fast-send", event.time)
            summary["timing.last-fast-send"] = event.time
        elif event.event in ("complete", "halted", "expired", "stopped", "missed-start"):
            summary.setdefault("termination.reason", event.event)
            summary.setdefault("termination.at", event.time)
    if ("termination.reason" not in summary and "deadline" in summary
            and summary.get("state") in ("expired", "stopped")):
        summary["termination.reason"] = summary["state"]
        summary["termination.at"] = summary["deadline"]


def add_event_counts(summary, events):
    counts = collections.Counter(
        "forwarded" if e.event in ("forwarded-slow", "forwarded-fast") else e.event
        for e in events
    )
    for event, count in counts.items():
        summary[f"events.{event}"] = count


def add_hook_counts(summary, events):
    counts = collections.Counter(e.source for e in events if e.event == "dispatched")
    for source, count in counts.items():
        summary[f"hooks.{source}"] = count


def add_latency_stats(summary, latencies_ms):
    if latencies_ms:
        latencies_ms.sort()
        summary["latency-ms.count"] = len(latencies_ms)
        summary["latency-ms.min"] = f"{latencies_ms[0]:.1f}"
        summary["latency-ms.mean"] = f"{statistics.fmean(latencies_ms):.1f}"
        summary["latency-ms.p50"] = f"{percentile(latencies_ms, 50):.1f}"
        summary["latency-ms.p95"] = f"{percentile(latencies_ms, 95):.1f}"
        summary["latency-ms.max"] = f"{latencies_ms[-1]:.1f}"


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
