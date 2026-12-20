# Setting values

A config setting with a fixed set of values (compression, h2c, temporality, content, color, protocol, a TLS mode, traceFormat, hourlyKeyType, the checks) used to be tested with the value its scenario's author thought of, mostly the default. Bug 5 of the 2026-12-01 review hid in a key type only a non-default value reached.

1. **Every allowed value appears in at least one scenario's config (Peter, 2026-12-02, Q5).** A setting value is something a proxy user picks and sees, so it is tested in Gherkin, not only in a unit test.
2. **One list per setting.** `src/hotline-proxy-config/choices.go` holds each setting's allowed values, the default first; the loader refuses any other value with "`<setting> <value>` must be a, b or c". A setting written but left empty, such as `traceFormat: ""`, takes the default, except `traceFormat`, which was refused before and still is. `config.Choices()` says where the config writes each setting.
3. **The feature run checks it.** The feature tests note every setting value of every config file they write; the whole run (`HOTLINE_FEATURES` empty) fails and names each listed value no config gave. A value counts only when written out, so a default is written once too. The first run named 11 values; scenarios now use them all, among them telemetry compression and the admin port's `mode: sign`, which no scenario had tried.

## Tripwires (2026-12-02)

- Confirmation: `src/hotline-proxy-config/choices.go` defines `Choices`, and `features_test.go` fails on `settings.unused()`.
- Revisit if: most values the check names change nothing a user can see; those would then get unit tests instead.
