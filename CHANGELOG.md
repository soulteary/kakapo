# Changelog

## v2027.01.01 - 2027-01-01

- Update Wails and its JavaScript runtime together to 3.2.0, and refresh Go dependencies.
- Build with Bun 1.5.0 and Vite 8.4.6. Refresh the CI and release actions.

## v2026.12.12 - 2026-12-12

- Build with Go 1.27.5.
- Separate translation history conversion and chat response decoding, and test shared provider credential lookups.

## v2026.11.26 - 2026-11-26

Update the build to Go 1.27.4, Wails v3.1.0 and Bun 1.4.5 with the current frontend/system dependencies. This replaces the previous Wails beta build baseline. Existing credential recovery markers and storage safety boundaries remain applicable; this release does not introduce a new data migration. The macOS universal bundle retains an ad-hoc signature; it is not Developer ID notarization.



## v2026.11.02

- Require native macOS storage/Keychain integration, strict ad-hoc signature verification and both universal architectures before release.

- Omit arbitrary frontend event payloads and JSON decoder details from logs and error responses. Malformed input still returns HTTP 400; valid request and event response shapes are unchanged.
- Keep provider error bodies, malformed success bodies and low-level transport/read errors out of translation diagnostics. Preserve error kinds and HTTP status; retain `APIError.Detail` for source compatibility without populating or formatting it.
- Prevent new credentials from being sent to an old endpoint after failed settings persistence. Durably mark pending credential changes, block translation until explicit recovery, and read configuration/credentials as one process-local snapshot without holding locks over upstream requests.
- Expose pending-provider recovery state, retain new-card identities across retries, reject duplicate identifiers before mutation, and normalize already-absent Keychain deletion for safe recovery. Existing settings and Keychain account names remain valid.
- Preserve committed settings and history when a replacement write fails. Sync a private same-directory temporary file, atomically replace the destination and sync its directory. Disclose post-replacement sync uncertainty; reject symlink, non-regular and read-only destinations.
- Report unavailable history and retry initialization after storage recovery instead of reporting empty or cleared data.
- Update the application dependency golang.org/x/net to v0.62.0 and pin the verified Bun build tool to 1.4.4. Module-only advisories are not reported as exploitable application vulnerabilities.
- Report history deletion failures instead of returning success while data remains. An already absent history file remains a successful clear.
- Decode history and nested results once while retaining legacy key compatibility and replacement-on-success semantics. Linux paired microbenchmarks show reduced decode time and allocations; this is not an end-to-end translation latency claim.
- Add Linux behavior tests across configuration, history, translation, HTTP services, event lifecycle and desktop assembly. Require at least 95% total statement coverage in CI and release reports.
- Run universal macOS packaging checks on Go and frontend changes, and correct the runtime, platform and deployment documentation.

### Upgrade and rollback

Stop the application before replacing it; use a single instance per configuration directory. No data format migration or new persistent volume is required. Existing history, logs, backups and exports are not rewritten: restrict access, handle retained or exported copies under the applicable retention policy, and rotate exposed credentials. Older versions can read the same files, but mixed versions or rollback can resume unsafe error forwarding and false-success history clearing. Existing absence of cross-process storage locking is unchanged. Old binaries ignore pending credential markers: never run mixed versions, and never roll back or restore only the JSON while a marker is nonempty or credential/endpoint correspondence is uncertain. Complete explicit recovery first.

Atomic replacement requires a writable directory, a filesystem supporting file/directory synchronization and same-directory rename, and space for both file versions. Convert intentional symlinks to private regular files before upgrade; preserve required ACL/attribute or hard-link copies separately. Mount the whole configuration directory rather than individual JSON files. After a process exit, private `.kakapo-*.tmp` files may remain; stop all instances and inspect them before retention/cleanup. A committed replacement with a directory-sync error must be inspected before retrying an append. These persistence changes do not introduce a cross-file or Keychain atomic transaction. Pending credential metadata provides fail-closed recovery and must not be manually removed to resume traffic.
