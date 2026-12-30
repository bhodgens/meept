## Variant: settings — session aging (V1s)

### Design stance
Keep hot and rolls together are daemon settings. The settings page puts rollover defaults first (including prune instead of archive), then collection retention, then a live preview. The keep hot period is an OVERRIDE for collection members: the grace rules do not apply. Default keep hot 90 days. Default checkbox "never archive hot sessions" is on: members are never archived or pruned.

### Card order and choices
1. Card "rollover defaults":
   - archived grace: 45 days after last activity. The wait for sessions with the soft-archive flag. Eligible when archived=1 AND last activity older than 45 days. Hint shows an example: archived 20 days ago still hot; 46 days ago eligible.
   - cold grace: 365 days after last activity. The wait for sessions never archived. Example: last active 300 days ago still hot; 400 days ago eligible.
   - check interval: 24 hours
   - archive directory: data_dir/archive
   - prune instead of archive: toggle (off by default). Eligible sessions are deleted instead of moved to archive files. keep hot still applies.
2. Card "collection retention":
   - toggle "keep collection members hot" (on)
   - checkbox "never archive hot sessions" (default on). Members stay in the hot sessions.db permanently. Rollover and prune skip them. Uncheck to use the keep hot period.
   - number "keep hot period" (90 days after last activity, disabled while never-archive is on). Override: grace rules are skipped. Member eligible at last activity + 90 days.
   - toggle "roll collection sessions together" (on by default)
3. Card "effective policy · preview": pick a collection. Shows never-archived state, or the eligible date (last activity + N days), and the rollover line (one archive file, per-member buckets, prune, or skipped by aging).
4. Language is aligned: every day-count field says "days after last activity". Check interval says "hours".
5. Save bar appears when the draft differs from saved values. Reset and apply.

### Trade-offs
- Strong at: one place to understand and change retention. Preview shows the effect before save. Grace hints explain what each rule means with examples.
- Weak at: no per-collection or per-session override.

### Best for
Owners tuning one retention policy for a single-user or small-team daemon.

Open: `sketches/collections/07-aging-settings/index.html`
