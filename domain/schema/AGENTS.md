# Juju Schema Rules for Coding Agents

These rules apply to `domain/schema/` and its sub-packages and supplement the
[domain guidance](../AGENTS.md).

## Schema Evolution

- Before editing an existing schema patch, check its release history and the
  supported upgrade path for the target release. Distinguish beta-only changes
  from patches shipped in release candidates or final releases.
- Preserve existing patch contents and ordering when supported installations
  must upgrade in place. Patch hashes form a chain; changing an applied patch
  or inserting one before it breaks that chain.
- Base schema files may change when no supported in-place upgrade depends on
  their existing contents. Do not require an incremental patch solely because
  a file existed in a beta. Check the applicable upgrade policy and migration
  path before deciding.
- For incremental changes within the same major.minor version, add a
  `.PATCH.sql` file under `dqlite/controller/sql/` or `dqlite/model/sql/`.
  Register it in `controllerPostPatchFilesByVersion` in
  [controller.go](controller.go) or `modelPostPatchFilesByVersion` in
  [model.go](model.go), at the version where it is first applied. File
  creation alone does not register a post-patch.
- Verify fresh database creation and supported cumulative in-place upgrades,
  including preservation or intentional transformation of existing data. Use
  the schema suites in [controller_schema_test.go](controller_schema_test.go)
  and [model_schema_test.go](model_schema_test.go).

## PostgreSQL Schema

The PostgreSQL schema is only used by tests; controllers use dqlite. It is
generated from the dqlite schema, so a dqlite change must include the
regenerated files.

- Run `go generate ./domain/schema` after changing SQL files, triggers or
  registered post-patches. The tests in `generate/pgschemagen` fail if the
  generated files are out of date.
- Do not edit `postgresql/<namespace>/sql/`. Extend the translator in
  `generate/pgschemagen` when it rejects a form that has a general PostgreSQL
  equivalent.
- Tables, matching keys, view sources and trigger functions must be defined
  before they are used. The generator reports a wrong order and does not
  change it.
- Post-patches may create objects, add columns and change rows. The generator
  does not support dropping or renaming objects yet.
- Constraint tables have an explicit `rowid` column in PostgreSQL, so inserts
  into them must list their columns.

### Overrides

An override corrects one translated patch. Prefer to fix the dqlite schema, if
its release history allows that. An override is temporary, and is removed when
the dqlite schema no longer needs it.

`postgresql/<namespace>/overrides/<patch>.diff` is a unified diff of the
translated patch, preceded by headers:

```diff
# Reason: PostgreSQL requires a join condition on every JOIN.
# Remove-when: the view uses CROSS JOIN
@@ -40,1 +40,1 @@
-JOIN agent_version AS av;
+CROSS JOIN agent_version AS av;
```

To write one, print the translated patch, edit a copy and compare them:

```sh
cd domain/schema
go run ../../generate/pgschemagen -raw model/0290-agent-version > /tmp/raw.sql
cp /tmp/raw.sql /tmp/new.sql
"$EDITOR" /tmp/new.sql
diff -U1 /tmp/raw.sql /tmp/new.sql
```

- Each hunk must match exactly one place. Line numbers may drift.
- Generation fails once the overridden SQL changes. If the `Remove-when`
  condition is met, delete the override and regenerate. Otherwise update it.
- A hunk that only adds lines still applies after the dqlite schema is fixed.
  Such an override also needs a `# Needed-while:` header, with dqlite schema
  text that makes it necessary. Generation fails once that text is gone.
