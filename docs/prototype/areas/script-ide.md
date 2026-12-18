# Script IDE

The Script IDE opens a scratch Python cell by default. When the shell selects a
`.py` project file, it supplies the file path and contents to the panel; edits
can be saved through the shell-provided save callback. Saving is available only
for a selected file with a save callback. A failed save remains visible in the
panel and is also sent to the workbench log.

Run executes the current editor contents in the persistent Python kernel.
Standard output and tracebacks appear below the editor; a Python exception does
not discard the kernel namespace, so users can correct the code and run again.
If the kernel process exits unexpectedly, the next execution starts a fresh
kernel. Namespace state is then lost, and the failure is surfaced in the
execution output. Scratch execution remains available without an open file.

## Trust boundary

The Python kernel is a separate local process, **not a sandbox**. It runs with
the current user's permissions and can access files, launch processes, and use
the network. Only execute code you trust. Keeping execution in a child process
is an isolation boundary for the UI, not a security restriction on Python.
