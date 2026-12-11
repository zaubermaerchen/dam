# dam

`dam` is a release gate for Unix pipelines. With a positive relative duration,
it starts a timer when the first non-empty read from standard input completes
and holds the beginning of the stream until that duration elapses. The gate can
instead be opened by an absolute local datetime, `SIGUSR1`, `SIGUSR2`, or the
presence of a regular file. It is a one-way gate: once released, it stays open
and forwards the rest of the stream unchanged. It also reports its version to
stdout without reading standard input.

```text
producer | dam duration:3s | consumer
```

## Choosing a tool

Several Unix tools control when commands run or data becomes available, but
they serve different purposes:

| Tool | Primary purpose | Producer can start immediately? | What determines downstream availability? |
| --- | --- | --- | --- |
| `at` | Schedule command execution | No, for the scheduled command | Scheduled time |
| [`delay`](https://github.com/rom1v/delay) | Apply a constant delay to stream data | Yes | Per-data delay |
| `sponge` | Read all input before writing output | Yes | EOF |
| `dam` | Gate a running pipeline | Yes | Configured release condition |

For example:

```bash
slow-producer | dam datetime:2099-12-31T23:59 | consumer
```

Here, `slow-producer` starts immediately and can fill `dam`'s bounded buffer,
with normal pipe backpressure after that. `consumer` receives no data until the
gate opens at the configured local deadline. Use a command scheduler such as
`at` instead when the producer itself should not start until the scheduled
time.

## Related pipeline tools

In a conventional Unix pipeline, a pipe primarily carries data from one process
to another. Pipe-driven software also gives meaning to the flow itself. The
small, composable tools below make that flow observable and controllable without
needing to understand the contents of the data being transferred.

External conditions or signals can control flow, while flow and lifecycle
transitions can drive other behavior, such as hooks or notifications. The
presence, absence, and transitions of flow can themselves act as signals. Each
tool has a distinct role; they do not all provide every capability.

An electrical circuit is a useful mental image for this interaction between
flow and signals, rather than a strict model of Unix pipes.

| Tool | Role |
| --- | --- |
| [`khsier`](https://github.com/zaubermaerchen/khsier) | Observe flow and lifecycle transitions |
| [`pipewisp`](https://github.com/zaubermaerchen/pipewisp) | React to lifecycle transitions |
| [`dam`](https://github.com/zaubermaerchen/dam) | Hold flow until release conditions are satisfied |
| [`outage`](https://github.com/zaubermaerchen/outage) | Cut flow when a condition is triggered |
| [`sluice`](https://github.com/zaubermaerchen/sluice) | Switch flow between open and closed states |

## Install with Homebrew

Install from the [Homebrew tap](https://github.com/zaubermaerchen/homebrew-tap):

```bash
brew install zaubermaerchen/tap/dam
```

Alternatively, add the tap first:

```bash
brew tap zaubermaerchen/tap
brew install dam
```

## Build

Go 1.22 or later is required.

```bash
go build -o dam ./cmd/dam
```

## Usage

```text
dam CONDITION [--or CONDITION]... [--buffer-size SIZE] [--events-fd N] [--pidfile PATH]
dam -h
dam --help
dam --version
dam --describe
```

Every release condition is a prefixed positional `CONDITION`:

```text
duration:DURATION
datetime:YYYY-MM-DDTHH:MM[:SS]
datetime:YYYY-MM-DDTHH:MM:SS[Z|+HH:MM|-HH:MM]
signal:USR1
signal:SIGUSR1
signal:USR2
signal:SIGUSR2
file:PATH
```

`duration:DURATION` accepts Go's `time.ParseDuration` syntax (for example
`500ms`, `3s`, `2m`, or `1h30m`). `0s` is valid and immediately satisfies its
condition; negative and malformed durations are errors. Positive duration
conditions start from completion of the same first non-empty stdin read, and
multiple distinct durations are allowed.

`datetime:YYYY-MM-DDTHH:MM[:SS]` is an absolute local datetime monitored from
startup. Seconds default to `00` when omitted. Years must be between `0001` and
`9999`; invalid calendar dates, fractional seconds, and non-existent local times
during a daylight-saving transition are rejected. If a local time occurs twice,
the earlier instant is selected. Multiple distinct
datetime conditions are allowed.
Datetime deadlines use wall time: if the system is suspended across a deadline,
the condition is satisfied promptly after resume. The implementation periodically
rechecks the wall clock while waiting; its check interval is not a CLI guarantee.
Other discontinuous wall-clock changes have no additional timing guarantee.

`datetime:YYYY-MM-DDTHH:MM:SS[Z|+HH:MM|-HH:MM]` accepts a strict RFC 3339
timestamp with an explicit UTC timezone (`Z`) or numeric offset. Explicit
timezone forms require seconds and are independent of the process local
timezone. Fractional seconds, lowercase `z`, named or IANA timezones, and
malformed offsets are rejected.

`signal:USR1` and `signal:SIGUSR1` are equivalent, as are `signal:USR2` and
`signal:SIGUSR2`. Signal conditions are available on supported Unix targets.
`file:PATH` releases when `PATH` resolves to a regular file on every target.
The first colon separates the type from the source, so additional colons in a
file path, including a Windows drive-letter colon, are preserved. Paths are
not normalized or expanded; relative paths use the startup working directory.

`--buffer-size SIZE` and `--buffer-size=SIZE` set the maximum amount of
pre-release stream data held in memory. The default is `64K`. `SIZE` must be a
positive integer number of bytes, or a positive integer followed by `K`, `k`,
`M`, `m`, `G`, or `g`; suffixes use binary multipliers (1024, 1024², and
1024³). Values such as `0`, negative numbers, decimals, `KB`, and `KiB` are
invalid. The option may appear before, between, or after conditions and
`--or` alternatives; when repeated, the last value wins. This option does not
itself provide a release condition.

`--events-fd N` and `--events-fd=N` enable newline-delimited JSON events on a
dedicated, already nonblocking writable pipe, FIFO, or socket descriptor on
Unix, or a verifiable `PIPE_NOWAIT` pipe handle on Windows. Regular files and
blocking descriptors are rejected at startup with exit status 2 before stdin
is read. N must be between 3 and 2147483647, the C `int` maximum; larger
values are rejected with exit status 2. OpenBSD and AIX do not provide
`--events-fd`: the option fails there with exit status 2 and a diagnostic. On
Unix-like systems `dam` sets `FD_CLOEXEC` on descriptor N and on its internal
duplicate, and never changes N's status flags such as `O_NONBLOCK`. A successful OPEN transition emits exactly two
records, `release-selected` followed by `stream-open`, before the release
becomes visible to the data path. This also applies to a startup-satisfied
condition when stdin is still blocked or empty; an empty stdin that reaches
EOF without a release emits neither record. If a descriptor loses its
nonblocking state or a write fails, dam attempts one `events disabled: ...`
warning without waiting for stderr and continues the primary stream. Only
immediately before process exit, dam gives an outstanding warning one 10ms
timer budget; blocked stderr cannot prevent exit, and warning delivery remains
best effort. Completed warnings incur no wait, and warning failures do not
replace the primary error or exit status. A short
write may leave a partial final JSONL record. The descriptor and its mode
remain owned by the caller.
The pipeline data still flows only through stdout.

```bash
printf 'hello' | dam duration:3s
```

At least one condition is required. Conditions and `--buffer-size` may appear
in any order. Use `--or CONDITION` between alternatives; the equals form
`--or=CONDITION` is also accepted. Multiple alternatives are combined with OR.
Conditions joined by the exact literal ` && ` inside one argument form an AND
group: every member must be satisfied. Quote an AND group so the shell passes
the literal ` && ` to `dam`:

```bash
dam 'signal:USR1 && file:/tmp/ready'
```

The separator is exactly one ASCII space, `&&`, and one ASCII space. When
`&&` does not have an ASCII space immediately on both sides, it remains
literal text in a `file:` path, without a warning.
File paths retain leading and trailing whitespace; no trimming occurs:

| Quoted argument | Parsed file paths |
| --- | --- |
| `'file:a1 &&file:a2'` | One path: `a1 &&file:a2` |
| `'file:a1&& file:a2'` | One path: `a1&& file:a2` |
| `'file:a1  && file:a2'` | Two AND members: `a1 ` (trailing space) and `a2` |

The exact ` && ` separator always splits an argument, so it cannot be included
literally in a file path; shell quoting does not escape it for the parser.

In PowerShell, single quotes provide the same protection. In `cmd.exe`, use
double quotes around a compound value, for example
`dam "file:C:\ready && file:C:\approved"`; shell quoting only affects
how the argument reaches `dam`, not the condition parser itself.

Each AND member is latched once satisfied, so satisfaction order does not
matter and a file may be removed after its latch without closing the gate.
Equivalent duration values share one logical latch based on their parsed value
(for example, `duration:60s` and `duration:1m`), and equivalent datetime values
share one latch based on their resolved instant. Distinct values remain
independent conditions. A file path must not be empty; shell-style `~` and
environment-variable expansion are not performed.

`--version` is valid only as the sole argument and prints `dam <version>\n` to
stdout. Development builds use `dev`; release builds replace the version at
link time. The release workflow verifies the injected version with the Linux
amd64 artifact before publishing release archives.

## `--pidfile`

`--pidfile PATH` and `--pidfile=PATH` write the process ID of `dam` to `PATH`
so that a supervisor or script can send `dam` its release signals
(`signal:USR1`, `signal:USR2`) and stop it. The file is created with
[lapid](https://github.com/zaubermaerchen/lapid), which links a fully written
file into place and never overwrites an existing one, and is removed when `dam`
exits. `PATH` is resolved to an absolute path at startup, so a later change of
the working directory cannot move it. The option may be given once, and an
empty `PATH` is an error. It is available on Unix-like systems only; elsewhere
`--pidfile` is a startup validation error (exit status 2).

Precondition: the directory that holds the PID file must be writable only by the
user that runs `dam` and by root. `dam` removes the file only if it is still the
one it created, but that check and the removal are not atomic, so another user
who can write to the directory could replace the file in between. Use a private
directory such as one created by systemd's `RuntimeDirectory=`, `/run` (for a
service), or `$XDG_RUNTIME_DIR` (for a user), not a shared one such as `/tmp`.

The example uses a fresh directory per run, so a file left by an earlier run
can neither be mistaken for this run's file nor hide a startup failure.
`mktemp -d` creates a directory that only the current user can write to, and
the example stops if it fails. To keep it short, `dam` reads and writes files
and runs as a background job of its own, so the script can wait for `dam`
itself: until the PID file exists or `dam` has exited (for example with
status 2). It sends the signal only in the first case and exits with `dam`'s
status:

```sh
dir=$(mktemp -d) || exit 1
dam --pidfile "$dir/dam.pid" signal:USR1 <input.log >output.log &
job=$!
while [ ! -e "$dir/dam.pid" ] && kill -0 "$job" 2>/dev/null; do sleep 0.1; done
[ -e "$dir/dam.pid" ] && kill -USR1 "$job"
wait "$job"
status=$?
rm -rf "$dir"
exit "$status"
```

The PID in the file is the PID of `dam`, here also available as `$!`.
`input.log` must not be empty: with only `signal:USR1` and some held input,
`dam` cannot exit on its own before it receives the signal, so once the PID
file exists the PID still belongs to `dam`. The shell cannot close the gap
between checking the file and sending the signal completely: if `dam` ends in
between anyway (empty input, or a termination signal from elsewhere), the shell
reaps it and the signal could reach a process that reused its PID.

Operational notes:

- The PID file appears only after `dam` has started monitoring its release
  signals and probed its `file:` conditions, and before it reads standard
  input. Its existence therefore means `dam` is ready: send `signal:USR1` or
  `signal:USR2` only after the file exists, because an earlier signal is not
  received by `dam`.
- If a file already exists at `PATH`, or the file cannot be created, `dam`
  exits with status 2 and writes nothing to stdout, and it does not read stdin.
  An existing file is never overwritten. A file left behind by a `dam` that was
  killed with `SIGKILL` (or that crashed or lost power) is not cleaned up and
  must be removed before the next start.
- Do not trust the PID in a leftover file: the process ID may have been reused
  by an unrelated process. `dam` does not lock the file, check whether the
  recorded process is alive, or read it.
- The parent directory is not created; create it first. `dam` does not call
  `fsync`.
- The file is removed on normal end of input, when the reader of stdout goes
  away, and after a runtime error, before `dam` exits. If removal fails (for
  example because someone replaced or removed the file), `dam` writes a warning
  to stderr and keeps its exit status.
- With `--pidfile`, `dam` also catches `SIGTERM`, `SIGINT`, and `SIGHUP`. It
  removes the PID file without waiting for any stdin or stdout I/O, then
  re-raises the same signal, so a parent sees termination by that signal.
  Data that is held or still being written is discarded, and a warning written
  during this exit may be lost. A signal that was ignored when `dam` started
  (for example `SIGHUP` under `nohup`) stays ignored. Without `--pidfile`, `dam`
  catches none of these signals and the Go default applies, as before.
- `--pidfile` has no effect with `--help`, `--version`, or `--describe`.

## Machine-readable description

`--describe` is valid only as the sole argument and prints one compact JSON
object describing the current CLI, stream semantics, one-way release-gate
state machine, and empty `side_effects` array. It does not read stdin, start
condition monitoring, probe files, or allocate the pre-release buffer. An
exact `-h` or `--help` still takes priority when combined with `--describe`;
other combinations are argument errors. The schema version starts at `1`, and
the top-level fields are `schema_version`, `name`, `version`, `cli_schema`,
`stream_semantics`, `state_machine`, `side_effects`, and `capabilities`. The description
includes `condition_forms`, the exact ` && ` AND groups, both `--or CONDITION`
forms, and the bounded-buffer size grammar including its placement and last
value wins behavior. Duration metadata identifies the
`first-non-empty-read-completion` start and
`immediate-condition-satisfaction` for `0s`; satisfying that condition does
not by itself satisfy an AND group. The signal condition's capability is
reported for the current build. Timezone-less datetimes use the
`process-local-timezone-at-startup` timezone. When EOF or an error is observed
with held data, the state metadata describes release committing `open` before
the first stdout write, then the held bytes draining and
the automatic `buffered-eof-complete` or `buffered-error-complete` finishing
the already-observed terminal result without an additional EOF, error, or
external event.

`cli_schema.options` lists `--events-fd` and `--pidfile` with their syntax on
every platform. `capabilities` lists only the optional features that work on the
platform the binary runs on: `{"pidfile":true,"events_fd":{"profile":"best-effort"}}`
on Unix-like systems, `{"events_fd":{"profile":"best-effort"}}` on Windows,
`{"pidfile":true}` on OpenBSD and AIX, and `{}` elsewhere. Earlier versions
did not describe the event-FD interface.

```bash
dam --describe | jq .
```

`-h` and `--help` are equivalent. An exact help argument takes precedence over
all other arguments, prints the help text to stdout, and exits successfully
without reading stdin or starting release monitoring. `--version` also writes
its informational output to stdout without reading stdin. Forms such as
`--help=x`, `-help`, and other non-exact spellings remain ordinary argument
errors.
Argument errors do not print the full help text automatically.

## Migrating to v0.6.0

v0.6.0 aligns `dam` with the
[pipeline tools interface specification](https://github.com/zaubermaerchen/docs/blob/main/pipeline-tools/interface-spec.md).
Its full list of changes is in [docs/SPEC.md](docs/SPEC.md) §11.

- On Unix-like systems, when the reader of stdout goes away, `dam` now exits
  with status 0. Earlier versions were terminated by `SIGPIPE` (status 141 in a
  shell). Scripts that checked for 141 should check for 0 instead. Other
  platforms keep exiting with status 1 and a diagnostic.
- Every startup validation error now exits with status 2: unknown options,
  misplaced `--or`, invalid conditions, `--buffer-size` and `--events-fd`
  values and descriptors, `--version` or `--describe` with extra arguments,
  and signal conditions on platforms without signal support. Earlier versions
  exited with status 1 for all of these except an invalid `--events-fd`
  descriptor, which already exited with 2. Such errors read no stdin and write
  nothing to stdout. `dam` waits at most 200ms for the diagnostic, which may
  be lost, so a closed or blocked stderr neither kills `dam` nor prevents
  status 2.
- `--events-fd N` now accepts only values up to 2147483647. On OpenBSD and AIX
  it is rejected with exit status 2 (earlier versions accepted it and then
  failed to validate the descriptor).
- `dam` now also sets `FD_CLOEXEC` on the `--events-fd` descriptor you pass, not
  only on its internal duplicate.
- New option `--pidfile PATH` (Unix-like systems only); see
  [`--pidfile`](#--pidfile) for the directory precondition and the
  termination-signal behavior. Only when `--pidfile` is given, `SIGTERM`,
  `SIGINT`, and `SIGHUP` are caught: `dam` removes the PID file and then ends
  by the same signal. Without it nothing changes.
- `--describe` has a new top-level `capabilities` field, and `cli_schema`
  now lists the `--events-fd` and `--pidfile` options (on every platform,
  whether or not they work there). Consumers that validate the exact set of
  top-level fields or options must accept these additions.

## Migrating from v0.3.x

Release note: v0.4.0 is a breaking release for the command-line grammar. Bare
deadlines and the `--release-on` option are removed; prefix each condition and join
alternatives with `--or` instead. Existing invocations migrate as follows:

```text
dam 30s
  -> dam duration:30s

dam 2026-09-03T18:00
  -> dam datetime:2026-09-03T18:00

dam --release-on signal:USR1
  -> dam signal:USR1

dam --release-on=signal:USR1
  -> dam signal:USR1

dam --release-on signal:USR1 --release-on file:/tmp/ready
  -> dam signal:USR1 --or file:/tmp/ready

dam --release-on "signal:USR1 && file:/tmp/ready" --release-on signal:USR2
  -> dam "signal:USR1 && file:/tmp/ready" --or signal:USR2
```

The old forms above are migration references only and are rejected by v0.4.0.
See the usage and stream behavior sections for the complete condition and
monitoring contract.

## Stream behavior

- Every positive duration condition starts when the first non-empty read from
  stdin completes, not when the process starts. A `0s` duration satisfies its
  own condition immediately; an AND group may remain closed for other members.
  Every datetime condition is monitored from startup.
  With no input, a relative timer is never started and `dam` exits normally
  without waiting for a datetime condition.
- Each configured signal is monitored after argument validation and before the
  first input read. Any configured signal received before input opens the gate
  for all later input.
- File conditions are supported on all targets. Before reading stdin, `dam`
  checks every configured path once. A path that does not exist, including a
  dangling symlink, remains pending. Symlinks are followed; a path releases the
  gate only when its target is a regular file. A directory, FIFO, device,
  symlink loop, permission failure, or other file-status error remains pending
  and is retried while the gate is closed.
- The positional conditions and each `--or` group are combined with OR: the
  first satisfied release group opens the gate. Conditions within one argument
  joined by ` && ` are ANDed. No stream data is written to stdout before a
  release occurs.
- All initial file checks finish before the first open decision. Pending
  results, including stat errors and non-regular paths, do not produce
  diagnostics or override another release condition; they are retried while
  the gate remains closed.
- Startup validates all members before normal stream processing: syntax first,
  then platform capabilities, then every initial file probe. The initial file
  probe barrier covers every OR group. A signal received while that barrier is
  running is latched for its group, and pending file probes continue in the
  background after startup.
- EOF does not open the gate early. Data received before EOF is still held until
  a duration, datetime, signal, or file release. After the initial
  file checks succeed, empty stdin exits successfully without waiting for a
  configured release condition.
- Input is preserved byte-for-byte, including binary data.
- Before release, stream data is held in a bounded internal buffer. Its maximum
  size is controlled by `--buffer-size` (64K by default). The buffer grows as
  needed up to that maximum; once full, ordinary pipe backpressure limits the
  producer.
- After release, the gate stays open and subsequent input is passed through
  without another delay.
- Duration, datetime, and file monitoring stop when the gate opens or empty
  stdin reaches EOF. An in-progress file check is not awaited and its later
  result is ignored. The polling interval and exact detection latency are
  implementation details, not a stable interface.
- Once configured, `SIGUSR1` and/or `SIGUSR2` remain intercepted and ignored
  after release until the process exits, including when a duration, `0s`, a
  datetime, or a file condition opens the gate first. `dam` registers only
  configured signals for release. An unconfigured `SIGUSR1` or `SIGUSR2` does
  not open the gate. By default, [Go catches these signals without taking
  action](https://pkg.go.dev/os/signal#hdr-Default_behavior_of_signals_in_Go_programs);
  process environment can affect signal handling, so `dam` does not guarantee
  termination for an unconfigured signal.
- stdout contains stream data during normal operation. Help and version
  information are written to stdout; other usage messages and I/O errors are
  written to stderr. Startup validation errors (arguments, `--events-fd`,
  `--pidfile` misuse or an existing or uncreatable PID file, unsupported signal
  conditions) exit with status 2; failures while running,
  such as read and write errors, exit with status 1.
- On Unix-like systems, if the reader of stdout goes away (a write fails with
  `EPIPE`), `dam` stops and exits with status 0 without a diagnostic. It is not
  terminated by `SIGPIPE`, and a closed stderr does not terminate it either.

## Current scope

The current implementation provides a duration-, datetime-,
`SIGUSR1`/`SIGUSR2`-, and file-based one-way gate plus help and version
reporting. Repeated gate
transitions, configurable polling, spill-to-disk behavior, and
an initially-open mode are not implemented. File conditions work on Windows
and other targets. Signal release is not available on unsupported targets;
those builds accept duration, datetime, and file-only configurations,
including their supported combinations, but reject any configuration containing
a signal condition.

## Development

```bash
git ls-files -z -- '*.go' | xargs -0 gofmt -w
go test ./...
go test -race ./...
go vet ./...
```

Formatting covers every tracked Go file, including generated code. The
repository has no vendored code; revisit this policy before adding a vendor
tree. CI checks formatting on Ubuntu without modifying files. Run the same
check locally in Bash:

```bash
set -euo pipefail
unformatted=$(git ls-files -z -- '*.go' | xargs -0 gofmt -l)
if [[ -n "$unformatted" ]]; then
  printf '%s\n' "$unformatted"
  exit 1
fi
```
