# The calc benchmark

Three real bugs in a small Go package, each fixed in its own commit with a hidden test. Every hidden test checks several values, so a fix that hardcodes the one value a test used no longer passes: the first version of this benchmark had two tasks that accepted one, and `relay qualify` rejected them.

```sh
examples/benchmarks/calc/build.sh /tmp/bench/calc      # the same commits on every machine
relay mine    -repo /tmp/bench/calc -out /tmp/bench/tasks.jsonl
cp -r examples/benchmarks/calc/cases /tmp/bench/cases  # requirements, known-bad fixes, alternatives
relay qualify -tasks /tmp/bench/tasks.jsonl -cases /tmp/bench/cases
relay eval    -tasks /tmp/bench/tasks.jsonl -cases /tmp/bench/cases -solver relay:relay.json
```

Each case file in `cases/` numbers the requirements (the second marked `regression`, since tests that already passed are its right check), names a realistic wrong fix and a hardcoded one, and gives a different valid fix. All three tasks qualify: every wrong fix is refused and every alternative accepted.
