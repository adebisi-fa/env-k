# Tasks

## 1. Implementation

- [x] 1.1 Add `RawConfig`/`Resolve` to `internal/db`; flags override env components and `DATABASE_CREDENTIALS_JSON` fields
- [x] 1.2 Add `email.Values`/`FromValues`; flat `-smtp-*` flag fields override the one-line `SMTP_TRANSPORT_JSON`
- [x] 1.3 Replace the global flag set with server and migrate FlagSets; add general and database/SMTP flags
- [x] 1.4 Keep `-port`, `-socket-port`, `-ui-dist` behavior
- [x] 1.5 Document flag/env precedence and secret-in-argv exposure

## 2. Verification

- [x] 2.1 Unit tests: DB URI vs component conflict, flag overrides, JSON inheritance, flat SMTP config, disabled behavior
- [x] 2.2 Binary: `-h` lists all flags; `migrate -h` lists `-database-*`; URI+component conflict exits 1; flat SMTP without user exits 1
- [x] 2.3 Full server Go suite green
