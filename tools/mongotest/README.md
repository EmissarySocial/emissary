# mongotest

Tests that need a real MongoDB call this package before they connect, and it skips them when there is no server to use. It is for tests only, but it lives outside a `_test.go` file so that every package shares one implementation.

```go
mongotest.RequireReplicaSet(t, connection)

client, err := mongo.Connect(context.Background(), options.Client().ApplyURI(connection))
require.NoError(t, err)
```

- **`Require`** skips the test unless a server answers at the address.
- **`RequireReplicaSet`** also skips it unless that server belongs to a replica set, which transactions and change streams both need.

Both skip in `-short` mode without asking.

## Why each address is asked only once

CI runs without a MongoDB server, and a probe of an address with nothing behind it waits out its whole five-second timeout before it fails. Every helper used to probe once per test. In the CI run of 2026-11-28, 311 tests each waited five seconds: `service` passed its ten-minute limit, and `build`, `queries`, `queries/sync`, and `queries/upgrades` took three to four minutes each.

This package asks each address once per test binary, and every later test in that binary reuses the answer, so a package without a server now waits five seconds in all. The probe sends `hello` and reads `setName` from the reply, which only a replica set member sends. It runs on a context of its own, because one test's cancellation must not decide the answer for every test after it. Two tests asking about one address at once share a single probe, and a slow probe of one address does not hold up another.
