# Contract: build.log

The log of one build in `.sandcast/build/<target>/build.log`. It is for progress and diagnosis. The result of a build is its exit status and its report, never a line in the log, because commands inside the image can print any text.

## Markers

```text
### sandcast scan context: <build directory relative to the project>
### sandcast pass 1: <stage image>
### sandcast resolve: <stage image>
### sandcast pass 2: <image>
### sandcast scan outputs: <build directory relative to the project>
### sandcast verify: <image>
### sandcast push: <image>
### sandcast done: succeeded
### sandcast done: failed in <phase>
### sandcast done: interrupted in <phase>
```

- A marker stands on its own line and starts with `### sandcast `.
- `pass 1`, `pass 2` and `push` keep their text from earlier versions.
- `verify` and `push` appear only when that phase runs. After a failed verify there is no `push` marker.
- `<phase>` is one of the names above. The outcome line never contains error text.
- A log without an outcome line belongs to a running build or to one that was killed.
- The phases before the build lock write to stderr only: `planning ...`, `probing ...`, `building ...`.

## Quiet phases

| Phase | Output while it runs | Limit |
|---|---|---|
| scan context, scan outputs | none | bounded by the size of the build directory |
| pass 1, pass 2 | engine output | none; stalled after 25 minutes without output |
| resolve | none | 5 minutes |
| verify | none | the time limits of the checks |
| push | engine output, line by line | none; a large layer can be quiet, so the user decides |

## Push section

Everything after the push marker until the outcome line. Every line is complete and redacted when it is written. Placeholders have the form `${SANDCAST_SECRET_N}`. A line above 1 MiB is written as `[sandcast: line of <n> bytes left out]`.
