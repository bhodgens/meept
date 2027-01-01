# Typed-decode cost — measured benchmarks for `strictjson` decode modes and the RPC hot path

- **Scope:** leaf 04/03-typed-decode-benchmarks (`docs/plans/20261230-ci-typed-proof-program/04-runner-economics/03-typed-decode-benchmarks.md`)
- **Measured (UTC):** 2027-01-01T21:59Z
- **Branch / commit:** `plan/ci-typed-proof-program` @ `c95f72917c82bfa771759ee8ce2457291c69d1ed` (bench files updated after that commit: the two map-shaped hot-path baselines moved to `internal/strictjson/decode_bench_test.go` because the mapany ratchet bans new `map[string]any` in `internal/rpc`)
- **Go:** `go version go1.27.3 darwin/arm64` (Apple M2 Ultra, 24 logical CPUs)
- **Command (recorded run):**
  `go test -run '^$' -bench . -benchmem -count=5 ./internal/strictjson/ ./internal/rpc/`
- **Benchmarks:** `internal/strictjson/decode_bench_test.go` (strictjson + strictjson_test + the `RPC_HotPath_MapAny` / `RPC_HotPath_EncodeMap` untyped baselines), `internal/rpc/hotpath_bench_test.go` (`RPC_HotPath_Typed`, `RPC_HotPath_EncodeStruct`)

## Budget

`≤5%` regression versus the `map[string]any` baseline on the same payload
(branch orchestrator Q3; master exit criteria row *Typed decode hot path cost*:
"benchmarked; ≤5% regression or seam stays `Warn`").

## Payloads

Both bench files build byte-identical payloads once at package level; nothing
is constructed inside a timed loop (`decode_bench_test.go` uses
`benchPayloadClean` / `benchPayload`, `hotpath_bench_test.go` uses
`benchHotPathRetainClaim` / `benchHotPathRetainClaimExtra`).

| payload | bytes | JSON |
|---------|-------|------|
| `clean` | 169 | `{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"]}` |
| `extra_key` | 194 | `{"text":"CI shard 3 hit a bind error in e2e-fast","premises":["port reuse","shard retry","bind under load"],"source":"ci-timing","confidence":0.82,"tags":["ci","flaky"],"client_version":"1.4.0"}` |

- `clean` carries the `retainClaimParams` keys (`text`, 3 `premises`, `source`,
  `confidence`, 2 `tags`).
- `extra_key` adds one unknown top-level key (`client_version`) so Warn's
  unknown-key scan and Strict's rejection run on the same bytes as the
  `map[string]any` baseline.
- Encode rows marshal `{"id":"claim_9f3c2a41"}`: `rpcIDResult` (typed) versus
  `map[string]any{"id": id}` built per response (the pre-conversion shape).

## Measured cost (median of 5 runs)

Verdict column: `MET` when median ns/op is within the baseline + 5% on the same
payload row, `UNMET` when above +5%; `baseline` marks the `map[string]any`
reference rows. Delta = median typed ns/op against median baseline ns/op for
the same payload. B/op and allocs/op are stable across the 5 runs.

### `internal/strictjson` — typed decode vs `map[string]any`

| benchmark | payload | ns/op | B/op | allocs/op | verdict |
|-----------|---------|-------|------|-----------|---------|
| `BenchmarkStrictjson_Lenient_Typed/clean` | clean | 908.7 | 256 | 6 | MET (-51.9%) |
| `BenchmarkStrictjson_Warn_Typed/clean` | clean | 2626 | 841 | 16 | UNMET (+39.1%) |
| `BenchmarkStrictjson_Strict_Typed/clean` | clean | 1518 | 1338 | 15 | MET (-19.6%) |
| `BenchmarkStrictjson_MapAny_Baseline/clean` | clean | 1888 | 873 | 30 | baseline |
| `BenchmarkStrictjson_Lenient_Typed/extra_key` | extra_key | 1016 | 256 | 6 | MET (-51.1%) |
| `BenchmarkStrictjson_Warn_Typed/extra_key` | extra_key | 2967 | 881 | 19 | UNMET (+42.8%) |
| `BenchmarkStrictjson_Strict_Typed/extra_key` | extra_key (rejection path) | 1969 | 1612 | 24 | MET (-5.2%) |
| `BenchmarkStrictjson_MapAny_Baseline/extra_key` | extra_key | 2078 | 905 | 32 | baseline |

### `internal/rpc` hot path — `retainClaim` params decode and `{id}` response encode

The `RPC_HotPath_MapAny/EncodeMap` baseline rows are measured in
`internal/strictjson` (they are reported under `pkg: …/internal/strictjson` in
the appendix) because the mapany ratchet blocks the map literals in
`internal/rpc`; payload bytes, the JSON call, and the local struct shape are
identical.

| benchmark | payload | ns/op | B/op | allocs/op | verdict |
|-----------|---------|-------|------|-----------|---------|
| `BenchmarkRPC_HotPath_Typed/lenient/clean` | clean | 885.6 | 256 | 6 | MET (-53.0%) |
| `BenchmarkRPC_HotPath_Typed/warn/clean` | clean | 2627 | 841 | 16 | UNMET (+39.3%) |
| `BenchmarkRPC_HotPath_Typed/strict/clean` | clean | 1519 | 1338 | 15 | MET (-19.5%) |
| `BenchmarkRPC_HotPath_MapAny/clean` | clean | 1886 | 872 | 30 | baseline |
| `BenchmarkRPC_HotPath_Typed/lenient/extra_key` | extra_key | 991.7 | 256 | 6 | MET (-52.3%) |
| `BenchmarkRPC_HotPath_Typed/warn/extra_key` | extra_key | 2937 | 881 | 19 | UNMET (+41.3%) |
| `BenchmarkRPC_HotPath_Typed/strict/extra_key` | extra_key (rejection path) | 1989 | 1612 | 24 | MET (-4.3%) |
| `BenchmarkRPC_HotPath_MapAny/extra_key` | extra_key | 2078 | 905 | 32 | baseline |
| `BenchmarkRPC_HotPath_EncodeStruct` | `{"id":...}` struct | 155.9 | 40 | 2 | MET (-61.8%) |
| `BenchmarkRPC_HotPath_EncodeMap` | `{"id":...}` map | 408.1 | 416 | 7 | baseline |

Row notes:

- `Strict .../extra_key` is the **rejection path**: `strictjson.Decode` returns
  `*UnknownFieldsError` and leaves the target untouched (each benchmark asserts
  that outcome once before the timed loop). Rejecting is not free: 1612 B/op and
  24 allocs/op.
- `Warn ...` rows: Warn emits one `slog.Warn` per unknown key. The benchmarks
  swap the default slog handler for `slog.DiscardHandler` for their duration, so
  the rows measure decode + `topLevelUnknownKeys` (the handler `Enabled` check
  stays in the path), not log formatting or I/O.
- `BenchmarkRPC_HotPath_EncodeMap` includes building the map literal per
  response, exactly as the converted handler did; `EncodeStruct` builds the
  struct value.
- `BenchmarkRPC_HotPath_EncodeStruct` measures the typed `rpcIDResult` marshal
  and must stay in `internal/rpc` because it references that type; the map
  baseline lives in `strictjson_test` for the ratchet reason above.
- Every bench function carries a pre-flight assertion outside the timed loop
  (type target populated, unknown key reported by Warn, `*UnknownFieldsError`
  by Strict) so a payload edit cannot silently change what is being measured.
- `-bench .` on `./internal/rpc/` also runs the two pre-existing
  `BenchmarkSecurityHandler_*` benchmarks; they are not part of this report and
  their 10 output lines are omitted from the appendix.

## Verdict

| pair (same payload) | typed ns/op | baseline ns/op | delta | verdict |
|---------------------|-------------|----------------|-------|---------|
| `retainClaim` params decode, Strict, clean payload (**promotion path**) | 1519 | 1886 | -19.5% | **MET** |
| `retainClaim` params decode, Warn (**current C2 default**), clean payload | 2627 | 1886 | +39.3% | **UNMET** |
| `retainClaim` params decode, Lenient, clean payload | 886 | 1886 | -53.0% | MET |
| `{id}` response encode, struct vs map | 155.9 | 408.1 | -61.8% | MET |

**Budget line.** ≤5% regression versus the `map[string]any` baseline on the same
payload. The params-decode pair the promotion gate cares about — Strict typed
decode versus `map[string]any` — is **-19.5%** (typed is faster
in ns), so the ≤5% budget **holds (MET)** and cost is not a blocker for
promoting a clean-payload seam to `Strict`. The mode currently deployed, `Warn`,
is **+39.3% over budget (UNMET)**: Warn's unknown-key second pass
adds roughly 1.1 µs over Strict (+73%) and costs 841 B/op at 16 allocs/op on
this payload.

**Gate consequence.** Because the Warn pair is UNMET, no seam is promoted by
this leaf: all C2 seams (`rpc.*`, `http.api`, `http.server`, `config.load`)
stay in `Warn` (the master C2 default). Promotion to `Strict` is the 05/02
rollout gate's decision and must cite the Strict row above; a promoted seam
drops the Warn second pass, and its measured cost stays inside the budget.

Allocation trade-off worth recording: Strict uses fewer allocations than the map
baseline (15 vs 30 allocs/op) but more bytes (1338 vs 872 B/op), because
`decodeStrict` decodes into a fresh copy of the target (`reflect.New`) before
assigning on success.

Noise caveat: this host was shared with other agent sessions during the
measurement, so numbers swing by up to ~20% between runs (the previous run of
the same benchmarks reported `RPC_HotPath_Typed/strict/clean` 1589 ns against
`MapAny/clean` 1934 ns). Re-measure on a quiet host before 05/02 relies on the
exact margin; the direction (Strict faster than map, Warn slower) is stable
across runs.

## Raw output (`-count=5`, verbatim)

The block below is the captured stdout of the recorded command, with only the
10 `BenchmarkSecurityHandler_*` result lines removed (see row notes).

```text
goos: darwin
goarch: arm64
pkg: github.com/bhodgens/meept/internal/strictjson
cpu: Apple M2 Ultra
BenchmarkStrictjson_Lenient_Typed/extra_key-24         	 1000000	      1015 ns/op	 191.15 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/extra_key-24         	 1000000	      1016 ns/op	 190.99 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/extra_key-24         	 1000000	      1012 ns/op	 191.71 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/extra_key-24         	 1000000	      1022 ns/op	 189.76 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/extra_key-24         	 1000000	      1021 ns/op	 190.01 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/clean-24             	 1314567	       915.7 ns/op	 184.56 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/clean-24             	 1328505	       906.7 ns/op	 186.40 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/clean-24             	 1316836	       907.8 ns/op	 186.16 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/clean-24             	 1316371	       912.9 ns/op	 185.13 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Lenient_Typed/clean-24             	 1324927	       908.7 ns/op	 185.98 MB/s	     256 B/op	       6 allocs/op
BenchmarkStrictjson_Warn_Typed/extra_key-24            	  406926	      2972 ns/op	  65.27 MB/s	     881 B/op	      19 allocs/op
BenchmarkStrictjson_Warn_Typed/extra_key-24            	  402433	      2944 ns/op	  65.89 MB/s	     881 B/op	      19 allocs/op
BenchmarkStrictjson_Warn_Typed/extra_key-24            	  411350	      2964 ns/op	  65.46 MB/s	     881 B/op	      19 allocs/op
BenchmarkStrictjson_Warn_Typed/extra_key-24            	  404493	      3010 ns/op	  64.45 MB/s	     881 B/op	      19 allocs/op
BenchmarkStrictjson_Warn_Typed/extra_key-24            	  386502	      2967 ns/op	  65.39 MB/s	     881 B/op	      19 allocs/op
BenchmarkStrictjson_Warn_Typed/clean-24                	  454204	      2623 ns/op	  64.43 MB/s	     841 B/op	      16 allocs/op
BenchmarkStrictjson_Warn_Typed/clean-24                	  461805	      2603 ns/op	  64.93 MB/s	     841 B/op	      16 allocs/op
BenchmarkStrictjson_Warn_Typed/clean-24                	  477874	      2626 ns/op	  64.35 MB/s	     841 B/op	      16 allocs/op
BenchmarkStrictjson_Warn_Typed/clean-24                	  444082	      2657 ns/op	  63.61 MB/s	     841 B/op	      16 allocs/op
BenchmarkStrictjson_Warn_Typed/clean-24                	  461450	      2639 ns/op	  64.03 MB/s	     841 B/op	      16 allocs/op
BenchmarkStrictjson_Strict_Typed/extra_key-24          	  607803	      1975 ns/op	  98.24 MB/s	    1612 B/op	      24 allocs/op
BenchmarkStrictjson_Strict_Typed/extra_key-24          	  606844	      1964 ns/op	  98.78 MB/s	    1612 B/op	      24 allocs/op
BenchmarkStrictjson_Strict_Typed/extra_key-24          	  606043	      1969 ns/op	  98.52 MB/s	    1612 B/op	      24 allocs/op
BenchmarkStrictjson_Strict_Typed/extra_key-24          	  617643	      1980 ns/op	  97.97 MB/s	    1612 B/op	      24 allocs/op
BenchmarkStrictjson_Strict_Typed/extra_key-24          	  573331	      1967 ns/op	  98.63 MB/s	    1612 B/op	      24 allocs/op
BenchmarkStrictjson_Strict_Typed/clean-24              	  820186	      1510 ns/op	 111.95 MB/s	    1338 B/op	      15 allocs/op
BenchmarkStrictjson_Strict_Typed/clean-24              	  745491	      1522 ns/op	 111.02 MB/s	    1338 B/op	      15 allocs/op
BenchmarkStrictjson_Strict_Typed/clean-24              	  790094	      1518 ns/op	 111.32 MB/s	    1338 B/op	      15 allocs/op
BenchmarkStrictjson_Strict_Typed/clean-24              	  754382	      1506 ns/op	 112.21 MB/s	    1338 B/op	      15 allocs/op
BenchmarkStrictjson_Strict_Typed/clean-24              	  827983	      1530 ns/op	 110.49 MB/s	    1338 B/op	      15 allocs/op
BenchmarkStrictjson_MapAny_Baseline/extra_key-24       	  563844	      2091 ns/op	  92.76 MB/s	     904 B/op	      32 allocs/op
BenchmarkStrictjson_MapAny_Baseline/extra_key-24       	  583612	      2085 ns/op	  93.03 MB/s	     905 B/op	      32 allocs/op
BenchmarkStrictjson_MapAny_Baseline/extra_key-24       	  576512	      2064 ns/op	  93.98 MB/s	     905 B/op	      32 allocs/op
BenchmarkStrictjson_MapAny_Baseline/extra_key-24       	  584853	      2076 ns/op	  93.43 MB/s	     905 B/op	      32 allocs/op
BenchmarkStrictjson_MapAny_Baseline/extra_key-24       	  590752	      2078 ns/op	  93.37 MB/s	     904 B/op	      32 allocs/op
BenchmarkStrictjson_MapAny_Baseline/clean-24           	  645381	      1893 ns/op	  89.26 MB/s	     872 B/op	      30 allocs/op
BenchmarkStrictjson_MapAny_Baseline/clean-24           	  632048	      1888 ns/op	  89.49 MB/s	     873 B/op	      30 allocs/op
BenchmarkStrictjson_MapAny_Baseline/clean-24           	  636916	      1882 ns/op	  89.78 MB/s	     873 B/op	      30 allocs/op
BenchmarkStrictjson_MapAny_Baseline/clean-24           	  625870	      1888 ns/op	  89.51 MB/s	     873 B/op	      30 allocs/op
BenchmarkStrictjson_MapAny_Baseline/clean-24           	  659362	      1893 ns/op	  89.26 MB/s	     872 B/op	      30 allocs/op
BenchmarkRPC_HotPath_MapAny/extra_key-24               	  574039	      2080 ns/op	  93.26 MB/s	     905 B/op	      32 allocs/op
BenchmarkRPC_HotPath_MapAny/extra_key-24               	  580794	      2059 ns/op	  94.21 MB/s	     904 B/op	      32 allocs/op
BenchmarkRPC_HotPath_MapAny/extra_key-24               	  576826	      2074 ns/op	  93.55 MB/s	     904 B/op	      32 allocs/op
BenchmarkRPC_HotPath_MapAny/extra_key-24               	  603019	      2083 ns/op	  93.16 MB/s	     905 B/op	      32 allocs/op
BenchmarkRPC_HotPath_MapAny/extra_key-24               	  575162	      2078 ns/op	  93.36 MB/s	     905 B/op	      32 allocs/op
BenchmarkRPC_HotPath_MapAny/clean-24                   	  627292	      1902 ns/op	  88.87 MB/s	     872 B/op	      30 allocs/op
BenchmarkRPC_HotPath_MapAny/clean-24                   	  627710	      1860 ns/op	  90.85 MB/s	     872 B/op	      30 allocs/op
BenchmarkRPC_HotPath_MapAny/clean-24                   	  635414	      1886 ns/op	  89.61 MB/s	     872 B/op	      30 allocs/op
BenchmarkRPC_HotPath_MapAny/clean-24                   	  688520	      1893 ns/op	  89.28 MB/s	     873 B/op	      30 allocs/op
BenchmarkRPC_HotPath_MapAny/clean-24                   	  640376	      1861 ns/op	  90.80 MB/s	     872 B/op	      30 allocs/op
BenchmarkRPC_HotPath_EncodeMap-24                      	 2943817	       405.3 ns/op	     416 B/op	       7 allocs/op
BenchmarkRPC_HotPath_EncodeMap-24                      	 2944539	       408.1 ns/op	     416 B/op	       7 allocs/op
BenchmarkRPC_HotPath_EncodeMap-24                      	 2943608	       411.9 ns/op	     416 B/op	       7 allocs/op
BenchmarkRPC_HotPath_EncodeMap-24                      	 2924896	       409.0 ns/op	     416 B/op	       7 allocs/op
BenchmarkRPC_HotPath_EncodeMap-24                      	 2929064	       407.9 ns/op	     416 B/op	       7 allocs/op
PASS
ok  	github.com/bhodgens/meept/internal/strictjson	65.471s
goos: darwin
goarch: arm64
pkg: github.com/bhodgens/meept/internal/rpc
cpu: Apple M2 Ultra
BenchmarkRPC_HotPath_Typed/lenient/clean-24    	 1346523	       890.2 ns/op	 189.85 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/clean-24    	 1352521	       884.7 ns/op	 191.02 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/clean-24    	 1361060	       885.6 ns/op	 190.82 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/clean-24    	 1352841	       888.1 ns/op	 190.29 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/clean-24    	 1362783	       874.3 ns/op	 193.30 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/extra_key-24         	 1227337	       978.8 ns/op	 198.19 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/extra_key-24         	 1215592	       986.6 ns/op	 196.63 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/extra_key-24         	 1209088	       993.4 ns/op	 195.29 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/extra_key-24         	 1211546	       991.7 ns/op	 195.62 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/lenient/extra_key-24         	 1206570	       995.1 ns/op	 194.95 MB/s	     256 B/op	       6 allocs/op
BenchmarkRPC_HotPath_Typed/warn/clean-24                	  452571	      2599 ns/op	  65.02 MB/s	     841 B/op	      16 allocs/op
BenchmarkRPC_HotPath_Typed/warn/clean-24                	  467953	      2631 ns/op	  64.23 MB/s	     841 B/op	      16 allocs/op
BenchmarkRPC_HotPath_Typed/warn/clean-24                	  439296	      2627 ns/op	  64.33 MB/s	     841 B/op	      16 allocs/op
BenchmarkRPC_HotPath_Typed/warn/clean-24                	  462759	      2614 ns/op	  64.65 MB/s	     841 B/op	      16 allocs/op
BenchmarkRPC_HotPath_Typed/warn/clean-24                	  465117	      2640 ns/op	  64.02 MB/s	     841 B/op	      16 allocs/op
BenchmarkRPC_HotPath_Typed/warn/extra_key-24            	  416866	      2944 ns/op	  65.90 MB/s	     881 B/op	      19 allocs/op
BenchmarkRPC_HotPath_Typed/warn/extra_key-24            	  402008	      2952 ns/op	  65.73 MB/s	     881 B/op	      19 allocs/op
BenchmarkRPC_HotPath_Typed/warn/extra_key-24            	  430458	      2937 ns/op	  66.05 MB/s	     881 B/op	      19 allocs/op
BenchmarkRPC_HotPath_Typed/warn/extra_key-24            	  418150	      2890 ns/op	  67.13 MB/s	     881 B/op	      19 allocs/op
BenchmarkRPC_HotPath_Typed/warn/extra_key-24            	  417904	      2935 ns/op	  66.09 MB/s	     881 B/op	      19 allocs/op
BenchmarkRPC_HotPath_Typed/strict/clean-24              	  755672	      1528 ns/op	 110.57 MB/s	    1338 B/op	      15 allocs/op
BenchmarkRPC_HotPath_Typed/strict/clean-24              	  787876	      1512 ns/op	 111.79 MB/s	    1339 B/op	      15 allocs/op
BenchmarkRPC_HotPath_Typed/strict/clean-24              	  797713	      1520 ns/op	 111.15 MB/s	    1338 B/op	      15 allocs/op
BenchmarkRPC_HotPath_Typed/strict/clean-24              	  783171	      1518 ns/op	 111.32 MB/s	    1338 B/op	      15 allocs/op
BenchmarkRPC_HotPath_Typed/strict/clean-24              	  752659	      1519 ns/op	 111.23 MB/s	    1338 B/op	      15 allocs/op
BenchmarkRPC_HotPath_Typed/strict/extra_key-24          	  609484	      1990 ns/op	  97.47 MB/s	    1612 B/op	      24 allocs/op
BenchmarkRPC_HotPath_Typed/strict/extra_key-24          	  622515	      1980 ns/op	  97.97 MB/s	    1612 B/op	      24 allocs/op
BenchmarkRPC_HotPath_Typed/strict/extra_key-24          	  616909	      1985 ns/op	  97.75 MB/s	    1612 B/op	      24 allocs/op
BenchmarkRPC_HotPath_Typed/strict/extra_key-24          	  593394	      1989 ns/op	  97.53 MB/s	    1612 B/op	      24 allocs/op
BenchmarkRPC_HotPath_Typed/strict/extra_key-24          	  601292	      2001 ns/op	  96.95 MB/s	    1612 B/op	      24 allocs/op
BenchmarkRPC_HotPath_EncodeStruct-24                    	 7748946	       155.9 ns/op	      40 B/op	       2 allocs/op
BenchmarkRPC_HotPath_EncodeStruct-24                    	 7827315	       154.3 ns/op	      40 B/op	       2 allocs/op
BenchmarkRPC_HotPath_EncodeStruct-24                    	 7588928	       156.5 ns/op	      40 B/op	       2 allocs/op
BenchmarkRPC_HotPath_EncodeStruct-24                    	 7608230	       154.4 ns/op	      40 B/op	       2 allocs/op
BenchmarkRPC_HotPath_EncodeStruct-24                    	 7702803	       156.5 ns/op	      40 B/op	       2 allocs/op
PASS
ok  	github.com/bhodgens/meept/internal/rpc	56.556s
```
