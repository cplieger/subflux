# subflux 1.0

Version\: `1.0`

- [Shared concepts](#shared-concepts)
  - [The error envelope](#the-error-envelope)
  - [The wire version](#the-wire-version)
  - [Request ids](#request-ids)
  - [Accounts](#accounts)
  - [Request bodies](#request-bodies)
  - [Pages](#pages)
  - [Idempotency keys](#idempotency-keys)
  - [Tags and If-Match](#tags-and-if-match)
  - [Caching, waits and HTTP versions](#caching-waits-and-http-versions)
  - [How the TypeScript client reads an answer](#how-the-typescript-client-reads-an-answer)
- [Area `candidates`](#area-candidates)
  - [`POST /api/candidates/download` candidates.download](#post-apicandidatesdownload-candidatesdownload)
- [Area `document`](#area-document)
  - [`GET /.well-known/api-catalog` document.api\_catalog](#get-well-knownapi-catalog-documentapi_catalog)
  - [`GET /api/openapi.json` document.get](#get-apiopenapijson-documentget)
  - [`GET /api/reference` document.reference](#get-apireference-documentreference)
  - [`GET /api/version` document.version](#get-apiversion-documentversion)
- [Area `files`](#area-files)
  - [`DELETE /api/instances/{instance}/files/{name}` files.delete](#delete-apiinstancesinstancefilesname-filesdelete)
  - [`GET /api/instances/{instance}/files/{name}` files.get](#get-apiinstancesinstancefilesname-filesget)
  - [`POST /api/instances/{instance}/files/{name}/render` files.render](#post-apiinstancesinstancefilesnamerender-filesrender)
  - [`POST /api/files/resync` files.resync](#post-apifilesresync-filesresync)
  - [`POST /api/instances/{instance}/files/{name}/sync` files.sync](#post-apiinstancesinstancefilesnamesync-filessync)
  - [`PUT /api/instances/{instance}/files/{name}/timing` files.timing.save](#put-apiinstancesinstancefilesnametiming-filestimingsave)
  - [`POST /api/instances/{instance}/files/upload` files.upload](#post-apiinstancesinstancefilesupload-filesupload)
- [Area `history`](#area-history)
  - [`GET /api/history` history.list](#get-apihistory-historylist)
- [Area `instances`](#area-instances)
  - [`POST /api/instances/{instance}/candidates` instances.candidates](#post-apiinstancesinstancecandidates-instancescandidates)
  - [`GET /api/instances/{instance}/labels` instances.labels](#get-apiinstancesinstancelabels-instanceslabels)
  - [`GET /api/instances/{instance}/preview` instances.preview](#get-apiinstancesinstancepreview-instancespreview)
  - [`POST /api/instances/{instance}/search` instances.search](#post-apiinstancesinstancesearch-instancessearch)
  - [`POST /api/instances/{instance}/locks/{target}/{variant}/set-lock` instances.set\_lock](#post-apiinstancesinstancelockstargetvariantset-lock-instancesset_lock)
- [Area `jobs`](#area-jobs)
  - [`POST /api/jobs/{id}/apply-proposal` jobs.apply\_proposal](#post-apijobsidapply-proposal-jobsapply_proposal)
  - [`POST /api/jobs/{id}/cancel` jobs.cancel](#post-apijobsidcancel-jobscancel)
  - [`GET /api/jobs/{id}` jobs.get](#get-apijobsid-jobsget)
  - [`GET /api/jobs` jobs.list](#get-apijobs-jobslist)
  - [`GET /api/jobs/{id}/proposal` jobs.proposal](#get-apijobsidproposal-jobsproposal)
- [Area `languages`](#area-languages)
  - [`GET /api/languages` languages.get](#get-apilanguages-languagesget)
- [Area `library`](#area-library)
  - [`GET /api/library/items/{key}` library.item.get](#get-apilibraryitemskey-libraryitemget)
  - [`GET /api/library/roots/{root}/items` library.items](#get-apilibraryrootsrootitems-libraryitems)
  - [`POST /api/library/roots/{root}/rescan` library.rescan](#post-apilibraryrootsrootrescan-libraryrescan)
  - [`GET /api/library/roots/{root}` library.root.get](#get-apilibraryrootsroot-libraryrootget)
  - [`GET /api/library/roots` library.roots](#get-apilibraryroots-libraryroots)
  - [`GET /api/library/unidentified` library.unidentified](#get-apilibraryunidentified-libraryunidentified)
- [Area `media_servers`](#area-media_servers)
  - [`GET /api/media-servers/all` media\_servers.all](#get-apimedia-serversall-media_serversall)
- [Area `session`](#area-session)
  - [`GET /api/session` session.get](#get-apisession-sessionget)
- [Area `settings`](#area-settings)
  - [`GET /api/settings` settings.get](#get-apisettings-settingsget)
  - [`PUT /api/settings` settings.save](#put-apisettings-settingssave)
  - [`GET /api/settings/schemas` settings.schemas](#get-apisettingsschemas-settingsschemas)
  - [`POST /api/settings/test` settings.test](#post-apisettingstest-settingstest)
- [Area `sources`](#area-sources)
  - [`GET /api/sources/all` sources.all](#get-apisourcesall-sourcesall)
  - [`GET /api/sources/{source}/health` sources.health](#get-apisourcessourcehealth-sourceshealth)
  - [`GET /api/sources/{source}/root-folders` sources.root\_folders](#get-apisourcessourceroot-folders-sourcesroot_folders)
  - [`POST /api/sources/{source}/scan` sources.scan](#post-apisourcessourcescan-sourcesscan)
- [Area `status`](#area-status)
  - [`GET /api/status/codes/all` status.codes.all](#get-apistatuscodesall-statuscodesall)
  - [`GET /api/status` status.get](#get-apistatus-statusget)
- [Errors](#errors)
- [Shapes](#shapes)
  - [Shape `Agreement`](#shape-agreement)
  - [Shape `CandidateDoc`](#shape-candidatedoc)
  - [Shape `CandidateList`](#shape-candidatelist)
  - [Shape `CandidatesRequest`](#shape-candidatesrequest)
  - [Shape `CloseNameDoc`](#shape-closenamedoc)
  - [Shape `Code`](#shape-code)
  - [Shape `Condition`](#shape-condition)
  - [Shape `CopyDoc`](#shape-copydoc)
  - [Shape `Coverage`](#shape-coverage)
  - [Shape `CoverageCountDoc`](#shape-coveragecountdoc)
  - [Shape `CoverageDoc`](#shape-coveragedoc)
  - [Shape `CreditDoc`](#shape-creditdoc)
  - [Shape `DecisionDoc`](#shape-decisiondoc)
  - [Shape `DownloadRequest`](#shape-downloadrequest)
  - [Shape `Envelope`](#shape-envelope)
  - [Shape `Envelope.account_mismatch`](#shape-envelopeaccount_mismatch)
  - [Shape `Envelope.idempotency_credential_changed`](#shape-envelopeidempotency_credential_changed)
  - [Shape `Envelope.idempotency_in_flight`](#shape-envelopeidempotency_in_flight)
  - [Shape `Envelope.job_not_cancellable`](#shape-envelopejob_not_cancellable)
  - [Shape `Envelope.not_lockable`](#shape-envelopenot_lockable)
  - [Shape `Envelope.source_ambiguous`](#shape-envelopesource_ambiguous)
  - [Shape `Envelope.wire_mismatch`](#shape-envelopewire_mismatch)
  - [Shape `EnvelopeField`](#shape-envelopefield)
  - [Shape `EnvelopeRange`](#shape-enveloperange)
  - [Shape `ExposureDoc`](#shape-exposuredoc)
  - [Shape `ExposureReason`](#shape-exposurereason)
  - [Shape `ExternalIDsDoc`](#shape-externalidsdoc)
  - [Shape `FactKind`](#shape-factkind)
  - [Shape `FactSpec`](#shape-factspec)
  - [Shape `Facts`](#shape-facts)
  - [Shape `FactsDoc`](#shape-factsdoc)
  - [Shape `FieldDoc`](#shape-fielddoc)
  - [Shape `FieldErrorDoc`](#shape-fielderrordoc)
  - [Shape `FieldKind`](#shape-fieldkind)
  - [Shape `FileDoc`](#shape-filedoc)
  - [Shape `FileRefDoc`](#shape-filerefdoc)
  - [Shape `FileRefDocInput`](#shape-filerefdocinput)
  - [Shape `Fit`](#shape-fit)
  - [Shape `FlagsDoc`](#shape-flagsdoc)
  - [Shape `FolderState`](#shape-folderstate)
  - [Shape `HistoryDoc`](#shape-historydoc)
  - [Shape `ItemDoc`](#shape-itemdoc)
  - [Shape `ItemRowDoc`](#shape-itemrowdoc)
  - [Shape `JobDoc`](#shape-jobdoc)
  - [Shape `JobKind`](#shape-jobkind)
  - [Shape `JobOutcome`](#shape-joboutcome)
  - [Shape `JobPage`](#shape-jobpage)
  - [Shape `JobState`](#shape-jobstate)
  - [Shape `LabelDoc`](#shape-labeldoc)
  - [Shape `LabelsDoc`](#shape-labelsdoc)
  - [Shape `LanguageClass`](#shape-languageclass)
  - [Shape `LanguageCloseness`](#shape-languagecloseness)
  - [Shape `LanguagesDoc`](#shape-languagesdoc)
  - [Shape `Level`](#shape-level)
  - [Shape `List_HistoryDoc`](#shape-list_historydoc)
  - [Shape `List_ItemRowDoc`](#shape-list_itemrowdoc)
  - [Shape `List_UnidentifiedDoc`](#shape-list_unidentifieddoc)
  - [Shape `LockRequest`](#shape-lockrequest)
  - [Shape `MatchedBy`](#shape-matchedby)
  - [Shape `MediaKind`](#shape-mediakind)
  - [Shape `MediaServerDoc`](#shape-mediaserverdoc)
  - [Shape `NameDoc`](#shape-namedoc)
  - [Shape `NumberingDoc`](#shape-numberingdoc)
  - [Shape `NumberingScheme`](#shape-numberingscheme)
  - [Shape `OutcomeDoc`](#shape-outcomedoc)
  - [Shape `PrincipalDoc`](#shape-principaldoc)
  - [Shape `ProposalDoc`](#shape-proposaldoc)
  - [Shape `ProvenanceDoc`](#shape-provenancedoc)
  - [Shape `ProviderAnswer`](#shape-provideranswer)
  - [Shape `ProviderAnswerDoc`](#shape-provideranswerdoc)
  - [Shape `ProviderDoc`](#shape-providerdoc)
  - [Shape `ProviderHealth`](#shape-providerhealth)
  - [Shape `RangeUnit`](#shape-rangeunit)
  - [Shape `RenderDoc`](#shape-renderdoc)
  - [Shape `RenderRequest`](#shape-renderrequest)
  - [Shape `ResyncFile`](#shape-resyncfile)
  - [Shape `ResyncRequest`](#shape-resyncrequest)
  - [Shape `RootCountsDoc`](#shape-rootcountsdoc)
  - [Shape `RootDoc`](#shape-rootdoc)
  - [Shape `RootFolderDoc`](#shape-rootfolderdoc)
  - [Shape `RootFoldersDoc`](#shape-rootfoldersdoc)
  - [Shape `RootPage`](#shape-rootpage)
  - [Shape `RootSort`](#shape-rootsort)
  - [Shape `SchemaDoc`](#shape-schemadoc)
  - [Shape `SchemasDoc`](#shape-schemasdoc)
  - [Shape `Scope`](#shape-scope)
  - [Shape `SectionSchemaDoc`](#shape-sectionschemadoc)
  - [Shape `SegmentDoc`](#shape-segmentdoc)
  - [Shape `SegmentDocInput`](#shape-segmentdocinput)
  - [Shape `ServerLabelsDoc`](#shape-serverlabelsdoc)
  - [Shape `SessionDoc`](#shape-sessiondoc)
  - [Shape `SettingsDoc`](#shape-settingsdoc)
  - [Shape `SettingsMode`](#shape-settingsmode)
  - [Shape `SettingsSaveRequest`](#shape-settingssaverequest)
  - [Shape `SettingsSaved`](#shape-settingssaved)
  - [Shape `SettingsTestRequest`](#shape-settingstestrequest)
  - [Shape `SourceChoice`](#shape-sourcechoice)
  - [Shape `SourceDoc`](#shape-sourcedoc)
  - [Shape `SourceHealthDoc`](#shape-sourcehealthdoc)
  - [Shape `SourceKindDoc`](#shape-sourcekinddoc)
  - [Shape `Standing`](#shape-standing)
  - [Shape `StatusDoc`](#shape-statusdoc)
  - [Shape `SubtitleVariant`](#shape-subtitlevariant)
  - [Shape `SyncMethod`](#shape-syncmethod)
  - [Shape `SyncRequest`](#shape-syncrequest)
  - [Shape `TargetDoc`](#shape-targetdoc)
  - [Shape `TestResult`](#shape-testresult)
  - [Shape `TestSection`](#shape-testsection)
  - [Shape `TimingAction`](#shape-timingaction)
  - [Shape `TimingKind`](#shape-timingkind)
  - [Shape `TimingMethod`](#shape-timingmethod)
  - [Shape `TimingRequest`](#shape-timingrequest)
  - [Shape `TimingSkip`](#shape-timingskip)
  - [Shape `TimingVerdict`](#shape-timingverdict)
  - [Shape `TimingWire`](#shape-timingwire)
  - [Shape `TimingWire.identity`](#shape-timingwireidentity)
  - [Shape `TimingWire.linear`](#shape-timingwirelinear)
  - [Shape `TimingWire.piecewise`](#shape-timingwirepiecewise)
  - [Shape `TimingWire.shift`](#shape-timingwireshift)
  - [Shape `TimingWireInput`](#shape-timingwireinput)
  - [Shape `TimingWireInput.identity`](#shape-timingwireinputidentity)
  - [Shape `TimingWireInput.linear`](#shape-timingwireinputlinear)
  - [Shape `TimingWireInput.piecewise`](#shape-timingwireinputpiecewise)
  - [Shape `TimingWireInput.shift`](#shape-timingwireinputshift)
  - [Shape `TrackDoc`](#shape-trackdoc)
  - [Shape `UnidentifiedDoc`](#shape-unidentifieddoc)
  - [Shape `UnidentifiedReason`](#shape-unidentifiedreason)
  - [Shape `Unread`](#shape-unread)
  - [Shape `UploadRequest`](#shape-uploadrequest)
  - [Shape `Upstream`](#shape-upstream)
  - [Shape `VersionAnswer`](#shape-versionanswer)
  - [Shape `WhyNot`](#shape-whynot)

## Shared concepts

### The error envelope

Every refusal is one JSON object of at most 65,536 bytes (`MaxEnvelopeBytes` in Go, `MAX_ENVELOPE_BYTES` in TypeScript), decoded from its bytes by the same rules in Go (`DecodeEnvelope`) and TypeScript (`decodeEnvelope`)\: UTF-8 text with no byte order mark, nested at most 10,000 deep, naming no member twice in any object ([RFC 7493](https://www.rfc-editor.org/rfc/rfc7493) section 2.3), and each integer member a number whose exact value is a whole number, so `1.5e3` is 1500 and `1.00000000000000001` is no `retry_after_ms`. A reader reads an error body to that budget at most and treats a longer one as a failed read; the binder cuts a refusal's `fields` to fit it. The budget is apart from any download limit.

Its members are\:

- `code`\: required, one or more lowercase ASCII letters, digits and `_`.
- `message`\: required, at most 4 KiB.
- `remediation`\: required, at most 4 KiB.
- `request_id`\: required, this request's id, except that a replayed answer keeps the first request's.
- `reason`\: optional, the same grammar as `code`, at most 64 bytes.
- `fields`\: optional, at most 100 entries of `path`, `code`, `message` and, only on code `range`, `range`\: `of` (`value`, `characters`, `bytes` or `items`) with optional `min` and `max`, integers within ±(2^53 - 1) and `min` at most `max`. The writer writes a `path` in errcode's grammar (dotted members, each an ASCII letter then letters, digits and `_` in the case the row declares, each with optional `[...]` elements of 1 to 128 bytes), a `code` that is one of errcode's eight field codes or a code of the row's union, and the `message` itself\: one fixed sentence per field code, or the row code's remediation.
- `retry_after_ms`\: optional, an integer from 0 to 2^53 - 1.
- `upstream`\: optional, the other service behind a failure\: `service`, required, in the same grammar, and `status`, optional, from 100 to 599.
- `detail`\: optional, the code's typed detail\: a JSON object with at most 100 members per object and 100 items per array, nested at most 8 deep (the detail itself is 1), at most 4 KiB as RFC 8785 encodes it, and every string, member names included, one line of at most 512 bytes.

A known member present as `null` breaks its rule, and an unknown member is ignored, `null` or not. `internal_error` carries the message `internal error` and no optional member. The binder answers `internal_not_run` (500, `no_effect`) for a failure it knows had no effect, such as a reader's or a store lookup's panic before the handler ran, or an admission its row cannot take, so `internal_error` always means the request may have run. On a `Keyed` row, a panic while the request is read into the row's types is settled with the run, and answers `outcome_unknown` unless settlement finds a record of the run's credential and request ([Idempotency](https://github.com/cplieger/go/blob/dev/httpwire/docs/binder.md#idempotency)). [Answers and errors](https://github.com/cplieger/go/blob/dev/httpwire/docs/binder.md#answers-and-errors), in the server's guide, says when the server answers one code in place of another. No member carries another service's text\: a handler words a reason itself, in `message`, a `reason` or a typed `detail`, from facts it checked.

A refusal sent as written before the binder reads a `Keyed` row's idempotency slot carries `pre_lookup` in the document's `x-error-codes`\: it reports nothing about the key, so a resend under the same key may run. Whether the request had an effect is `no_effect`'s alone, which a `pre_lookup` code may lack, such as a guard's throttle that still counts the request. A `Keyed` row's own code is never `pre_lookup`.

`outcome_unknown` (502) answers a write whose effect is not known\: it may have run, so the person reads its result before sending it again. A row's union holds it exactly when the row can answer it. On a `Keyed` row the binder answers it to a run whose outcome the store does not establish, and a resend under the key replays the record that run committed or runs once more; it is httpwire's own code, never kept from a handler. Whether a `Keyed` client resends under the same `Idempotency-Key` is the client's choice. Any other write answers it through an `Owners` mapping that sends a store's unknown-commit error to it. A row that records an outside write's state answers a success naming that state, never `outcome_unknown`.

`action_unresolved` (409, `no_effect`) is a handler's refusal of a press while an earlier act on the same object has no settled outcome (app API layer guide 4.7); httpwire never answers it on its own. Its detail, `ActionUnresolved` in Go, carries `action_id`, the row that holds that act's state, and `since`, the time of the press it waits on. The code has no fixed delay\: an answer carries `retry_after_ms` and `Retry-After` when the handler sets `Error.RetryAfter` to the time left in the act's bound. An app's catalog set may give it other words but not another detail type. A `Keyed` row's handler that answers it keeps it, so a resend under the key replays it.

### The wire version

Every answer carries `Wire-Version`, the API's version as two numbers such as `3.4`, whatever a handler set. The first number grows when a client built for the version before can no longer rely on the API, and the second when something is added. So a client built for 3.4 works with 3.4 and every later 3 version, and neither with 3.3 nor with 4.0. A corrected text raises neither number. The row `document.version`, where the API serves it, answers the same number as JSON without a sign-in.

A write may name in `Wire-Version` the version its client was built for, and a `Keyed` write must. A version this API does not serve answers `wire_mismatch` (409), and so do a `Keyed` write naming none, a value that is no version, and two values that differ. Any other write naming none passes, whatever version the API has. The binder answers `wire_mismatch` before any handler, so it says that this request did nothing, and a client reads it with `no_effect` and `pre_lookup` whatever the document says. Any other answer to a write whose client this API does not serve is unknown to that client.

A `Keyed` write sent again gets its kept answer after an update of the server too, also from a version that no longer serves its client, and that answer carries the `Wire-Version` the request names. The version is part of what makes two requests the same, so a client built for 3.5 or 4.0 never gets an answer kept for one built for 3.4, which it may not be able to read. A `Keyed` write for a version this API does not serve is refused only once its key's lookup found no kept answer, so what the lookup itself refuses comes first. The refusal says nothing about an earlier request with the same key.

### Request ids

`X-Request-Id` goes both ways. An API answers with its context's id when that is valid, else the request's first `X-Request-Id` when that is valid, else a fresh one; a `Keyed` row's request always gets a fresh one, never the inbound one. A refusal written in front of the APIs, as `ListenerResponder` writes one, or by `Catalog.WriteError` outside an API reads no inbound header\: its id is the context's when valid, else the valid id the response already holds when it holds only one, else a fresh one. Every answer's `X-Request-Id` is this request's id, whatever a handler set, and a refusal's `request_id` is the same id, except that a replayed answer's body keeps the first request's.

### Accounts

`Account-Expect` is a request header\: one sf-string naming the account the request was built for, `""` signed out. A `Public` row ignores it. On any other row, a malformed one, two field lines, one naming another account than the principal's, `""` from a principal that is not signed out (an API key included), any value from a principal with no account hint, or none on a session's write or on any write to a row that signs a principal in or out, answers `account_mismatch` (409); any other request naming none passes. A row with `x-admitted-by` is checked by the adapter that member names. It holds a request that carries a session or an API key to the same rules, on a `Public` row too where it acts on that session, such as a sign-out. It asks for no account where nobody is known yet, such as at a sign-in.

`Account-Hint` is an answer header\: an sf-string naming a protected row's session account, `""` for a key or an anonymous principal, on every answer written once the principal is resolved, a replay, the guard's refusal and `account_mismatch` included, whatever a handler set. A sign-in or sign-out answer names the account it leaves signed in. An answer of a row with `x-admitted-by` carries it once the adapter has found the session or the key. A `Public` row reads no account, so its other answers carry none, and the client keeps the hint it last read; so does an answer written before the principal is resolved (the client floor, routing, the cross-origin check) and an `accounts_unavailable` the guard answers at admission.

### Request bodies

A row takes no request body, a JSON body or a bytes body of the media types its operation's `requestBody` lists. A bytes body is required\: an empty one answers `bad_body` (400) before the handler runs. One sent as another media type, or with two `Content-Type` field lines, answers `unsupported_media_type` (415); one declaring a length over the row's cap answers `body_too_large` (413) before the handler runs, and one that passes the cap while the handler reads it `upload_over_cap` (413, which may have run).

A JSON body is sent with `Content-Type: application/json` (a charset, if given, is `utf-8`); anything else answers `unsupported_media_type` (415). It must be one JSON value of UTF-8 text naming no member twice ([RFC 8259](https://www.rfc-editor.org/rfc/rfc8259) sections 4 and 8\: an unpaired surrogate escape is refused too), else `bad_body`; a Unicode noncharacter, literal or escaped, is admitted as sent. It is then decoded into the row's type, which admits no member the type does not declare, and a refusal there answers `invalid_body` (400). No answer repeats a name the sender made up\: an unknown member answers `unknown` at the object that holds it, and the `message` lists up to 20 of the names one such object takes, the body itself before any object in it, and an entry of a map under a key the server did not understand is named by its place in the body, `labels[#3]` for the third. A path value outside its type answers `invalid_path` (404). A query that breaks its row's types answers `bad_query` (400). An unknown parameter is not repeated either\: the `message` lists the ones the row takes. Its `fields` hold at most 100 entries, one for each refused parameter or item whose path the envelope can carry, and fewer when the envelope's byte bound needs it. On a row that declares a query, a query string that does not parse answers `bad_query` with no `fields`.

### Pages

A List row's query takes `cursor` (at most 1,416 bytes) and `limit` (1 to 200, 50 when absent). Its answer is\:

```json
{"items": [{"id": "j1"}, {"id": "j2"}], "offset": 2, "total": 5, "next_cursor": "...", "prev_cursor": "..."}
```

`offset` is the count of items before the page's first and `total` the count matching the query at this read, at most 999,999,999,999,999. `prev_cursor` is absent exactly when `offset` is 0, and `next_cursor` exactly when the page ends at `total`. A `prev_cursor` answers the `limit` items before the page in list order, or the first page when fewer precede it. The server refuses, as `internal_error`, a page that breaks these rules, a page holding more items than the request's `limit`, and a page with no items that names a `next_cursor`, which a client following cursors would read forever.

A cursor is a [go/sealed](https://github.com/cplieger/go/tree/dev/sealed) value that expires in 24 hours\: its payload is a direction byte and a position of at most 1,024 bytes, so a cursor is at most `sealed.ExpiringLen(1 + 1,024)`, 1,416 bytes. Its purpose binds it to the row's name and the route the API registers it at (its method and full path, including any prefix the row is served under), the values of the row's path wildcards as routed, the query parameters other than the page's as `url.ParseQuery` gives them, before they convert to the row's fields (a declared set sorted, its repeats dropped) and the request headers the row declares as received, on a row that is not `Public` the owner `WithCursorOwner` names for the principal, so only a principal it names the same owner for opens it, and the SHA-256 of the bind\: a value of the structure the handler walks, such as the generation of the table or index it pages, or nil, so a cursor opens only while the bind has the value it was sealed under. A cursor that does not open, being invalid, longer than 1,416 bytes, expired or sealed for other bindings, answers `cursor_invalid`, and the client drops the cursor and reads the list again from its first page\: the same cursor sent again is refused again while its cause holds. Cursors also stop opening after a key rotation, and at a restart when the server keeps no key ([`WithSealer`](https://pkg.go.dev/github.com/cplieger/go/httpwire#WithSealer)). A sealer that holds no key, such as the `Sealer` of a key file not yet created or already closed, answers a list read whose path, query and headers pass their checks `sealing_key_unavailable` (503) before its handler runs and before the cursor's length is checked. When the key is lost after that check, [`OpenCursor`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Call.OpenCursor) answers it to a read that sent a cursor. The client retries with the same cursor after the wait; the code is `no_effect` and `pre_lookup`, and every `List` row's union holds it. No other row holds it. A key lost once the cursor is open, or on a read that sent none, makes `SealNext` and `SealPrev` return an error. A handler that returns it answers `internal_error` unless the server maps that error. A handler that answers a success without opening the cursor its request sent, or a `cursor_invalid` or `sealing_key_unavailable` that `OpenCursor` did not issue, answers `internal_error`.

[`Seal`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Seal) and [`Open`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Open) use the same sealer for a handle bound to one purpose and one credential, which opens until the ttl `Seal` was given.

### Idempotency keys

A `Keyed` row requires one `Idempotency-Key` field line holding one quoted string of 22 to 255 base64url characters ([RFC 4648](https://www.rfc-editor.org/rfc/rfc4648) section 5; a UUID passes), with any spaces or tabs around it. The server checks the key's spelling and length alone. It checks the key after the path's empty and dot-segment values, the media type, the body's size and JSON form and `If-Match`, so a request one of those refuses gets that refusal first, or `wire_mismatch` when this API does not serve the version it names, and before any lookup. The path, query, headers and body are read into the row's types only once the lookup lets the request run. A missing key answers `idempotency_key_required`. A key outside that grammar, or more than one `Idempotency-Key` field line, answers `idempotency_key_invalid`. Any other row refuses the header with `idempotency_key_unsupported`, but for a row with `x-admitted-by`, which gives a resend no protection and may ignore the header. A key is held per row and key, and its record carries a digest of the admitting principal's kind and credential, which every lookup compares, so one principal never replays another's answer.

A resend with the same key is looked up as any request is. Under another credential than the record's it gets `idempotency_credential_changed`. Under the same credential, the same request gets the kept answer with the `Wire-Version` it names and its own `X-Request-Id`, and another request gets `idempotency_key_reused`. Two requests are the same when their path values, `Wire-Version`, declared headers as sent, the headers the guard reads for the row, `If-Match` tag and JSON body's bytes are, and, on a row that declares a query, their query parameters as parsed. A body spelled another way (member order, whitespace, `1` or `1.0e0`) or an optional member sent as its zero value makes another request, so a resend sends the bytes it sent first. The parsed query ignores the order of its names and how a value is percent-escaped, keeps the order of one name's values, and sorts a list the row declares as a set with its repeats dropped. A query that does not parse compares as its raw bytes. A row that declares no query ignores the query.

A request that reaches the key's claim while another on its row and key is looked up or run gets `idempotency_in_flight` (409) at once and runs nothing. Its `retry_after_ms` is always present\: the time left of the first request's run budget, at least 1 ms. A request past either cap on keyed requests in flight, 1,000 per credential and 10,000 overall, answers `idempotency_store_full` before the claim, a resend included.

A run's budget is the server's `WriteTimeout`, else 2 minutes. A kept answer replays until the key's lookup time, rounded up to a whole millisecond, plus the run's budget and the row's window, cut to whole milliseconds; the operation's `x-idempotency` gives the window as `window_s` in whole seconds, rounded down. A run whose outcome the server cannot establish answers `outcome_unknown`, as the error envelope describes. A resend under the key is then looked up as any request is\: a live record answers by the rules above, and an empty slot runs the request once more, unless this API no longer serves the version it names (`wire_mismatch`).

### Tags and If-Match

An `IfMatch` row takes one `If-Match` header holding one quoted tag\: missing is `if_match_required` (428), malformed `if_match_invalid`, another tag `stale_version` (412).

A tag is the store's own text, opaque to httpwire\: any run of visible ASCII other than `"` (an RFC 9110 section 8.8.3 strong entity-tag's characters, obs-text left out), sent inside `If-Match`'s quotes and answered in a read's `tag` field. httpwire hands an `IfMatch` row's handler the text inside the quotes, and the handler answers `stale_version` unless it equals the store's current tag byte for byte. A tag that an older file puts back after a restore must not match one read before, so the store keeps its revisions increasing across a restore, or puts its own epoch in the tag.

### Caching, waits and HTTP versions

Every answer carries `Cache-Control: no-store`, refusals, replays and bodiless answers included, whatever a handler set; a stream its producer writes carries `Cache-Control: no-store, no-transform`, so no compliant proxy transforms its events; one may still buffer them.

A refusal that carries a wait carries `Retry-After` in whole seconds, rounded up; the envelope's `retry_after_ms` gives the wait in milliseconds, rounded up. Every 429 has one. A `Retry-After` set in front of the server's writer, such as by a listener-wide rate limiter, can come with no `retry_after_ms`. The server's guide, [Answers and errors](https://github.com/cplieger/go/blob/dev/httpwire/docs/binder.md#answers-and-errors), says when a refusal carries a wait.

A row may also take request headers of its own, each an `in: header` parameter of its operation. A header name matches in any case. Each takes one value, and a required one missing, one sent twice, or a value outside its schema answers `bad_header` (400) with no `fields`, since a header name is never a field path. A header the server's sign-in check reads is an `in: header` parameter too, and that check refuses it with a code of its own in the operation's `x-error-codes`. Where only some callers send it, `x-principal-kinds` names them\: a sign-in session, an API key, or both. No row takes `Wire-Version`, `Wire-Passive`, `Account-Expect`, `X-Request-Id`, `Idempotency-Key`, `If-Match`, `If-None-Match`, a credential, body framing or connection header, or `Client-Version` as its own.

A client sends `Wire-Passive: ?1` on a read it starts on its own, such as the change feed's re-read after a `changed` frame or its catch-up, so the server counts the read as a poll, not as the person's activity. The first read when a view opens and a read the person asks for carry none. Only `?1` marks a read passive; the app's guard decides what counts as activity. Every row accepts it, and it changes nothing in the answer.

A `Raw` row answers over HTTP/1.1 or HTTP/2 only\: an HTTP/1.0 request to one answers `http11_required` (426, `no_effect` and `pre_lookup`) with `Upgrade: HTTP/1.1` and `Connection: Upgrade, close`, since HTTP/1.0 reads a closed connection as the answer's end and a cut download would read as whole. Every other row serves HTTP/1.0.

### How the TypeScript client reads an answer

`clientRequest` answers by the first of these rules that applies, and a failure is returned, never thrown.

#### Rule 1

`invalid`, with nothing sent\: an `undefined` spec; a spec whose method and path, as URL parsing resolves it with its dot segments, do not match its `route` (a HEAD matches its GET row's route, each `{name}` one non-empty segment, the path on the page's origin without userinfo); an `answers` status outside 2xx, `ifNoneMatch` on a method other than GET, a header `Headers` refuses, one named twice in any case, or one the transport sets; `replay` on a GET or HEAD, beside `setsAccount` or `ifNoneMatch`, or with a bytes body or answer; a spec with `replay` and no `opts.key` or one that is not 22 to 255 base64url characters, or without `replay` and with an `opts.key`; a `wire` that is not 16 lowercase hex digits; and an `opts.expect` that is no sf-string.

#### Rule 2

`network`, `timeout`, `cancelled`\: `network` and `timeout` mean no answer arrived; `cancelled` is the caller's signal firing, or an answer discarded because the signed-in account changed during the call (any answer to a read, or a write's 2xx or 3xx). `sent` is false only when the signal or the timeout had already fired before `fetch` was called; on a write, `sent: true` leaves the outcome unknown.

#### Rule 3

A redirect, either the browser's opaque one (the status-0 answer with no headers that is all `redirect: "manual"` lets a script see) or the 301, 302, 303, 307 or 308 itself in a runtime that does not filter it, such as Node\: `unexpected`, status 0.

#### Rule 4

Authority, before any success, 304 or envelope. Rules 5 to 7 read only an answer carrying a well-formed `Wire-Version`, which on a write must equal the spec's `wire` it sent. An answer with none, a malformed one, two combined (`a, b`), or on a write one other than the spec's `wire`, is `unexpected` with its status, a 304 or an envelope included. The one exception is a write's JSON 409 under another well-formed version whose envelope's code is `wire_mismatch`\: the binder answers it before any handler under every version, so it is `http` and the write ran nothing. A well-formed other version on a GET or HEAD is accepted and tells the page a new API version is out. The listener's own refusals in front of the API, such as `non_canonical_path` or `host_not_allowed`, carry the API's version when the app builds its writers with httpwire's `api.Responder()`, so they read as `http` like a row's own.

#### Rule 5

304 to a spec carrying `ifNoneMatch` (sent as `If-None-Match`)\: `{ok: true, status: 304, notModified: true, headers}`, before any success check or body read. A 304 to any other spec is `decode`.

#### Rule 6

A 2xx in `spec.answers`\: its body is decoded with `decode(body, response.status)`, read as `answers` declares for that status\: a `Blob` for `bytes`, the parsed JSON for `json`, `undefined` for `none`, which must be empty. A `types` entry carries no parameters, and the transport compares a media type by type and subtype alone. JSON is read as UTF-8 with a fatal decoder and refused when it names a member twice or holds a number token that rounds onto an integer it does not spell (`9007199254740993`). A wrong media type or a `decode` that throws is `decode`.

#### Rule 7

A 4xx or 5xx envelope\: `http` when `spec.codes` lists its code and `refused` otherwise, keeping its status, code and envelope. An `http` result also carries the envelope's `upstream` and `detail` when the envelope has them, and never invents one it lacks.

#### Rule 8

Any other 4xx or 5xx\: `unexpected`, with its status.

#### Rule 9

Anything else, such as an undeclared 2xx or a 300\: `decode`.

#### Body reads that fail

A body read that fails after the headers, under rule 6 or 7, is `truncated`, or `cancelled` or `timeout` when the caller's signal or the timeout aborted it.

## Area `candidates`

Subtitles a manual search found, downloaded by handle.

### `POST /api/candidates/download` candidates.download

Download a candidate

Starts a download job for a handle from instances.candidates; a handle starts one download. A resend with the same Idempotency-Key and body answers the same job.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Request body\: JSON [`DownloadRequest`](#shape-downloadrequest)

Parameters of candidates.download

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of candidates.download

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of candidates.download

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`job_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `document`

The API's own description\: its version, its OpenAPI document, its reference page and its API catalog.

### `GET /.well-known/api-catalog` document.api\_catalog

Read the API catalog

Answers the RFC 9727 API catalog, which links this API's document and reference.

Access\: public\: no credential

Adapter\: `document`

Answers of document.api\_catalog

| Status | Answer |
| --- | --- |
| 200 OK | bytes of `application/linkset+json` |

Errors of document.api\_catalog

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/openapi.json` document.get

Read the API document

Answers this API's committed OpenAPI document.

Access\: public\: no credential

Adapter\: `document`

Answers of document.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON any JSON value |

Errors of document.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/reference` document.reference

Read the API reference

Answers the reference page rendered from this API's OpenAPI document.

Access\: public\: no credential

Adapter\: `document`

Answers of document.reference

| Status | Answer |
| --- | --- |
| 200 OK | bytes of `text/html` |

Errors of document.reference

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/version` document.version

Read the API version

Answers the API's version, which every other answer carries as `Wire-Version`. A program asks here before its first write, and stops when it does not fit\: it fits when the first numbers are the same and the server's second number is not lower.

Access\: public\: no credential

Adapter\: `document`

Answers of document.version

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`VersionAnswer`](#shape-versionanswer) |

Errors of document.version

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `files`

Subtitle files beside a video\: upload, timing, sync and deletion.

### `DELETE /api/instances/{instance}/files/{name}` files.delete

Delete a subtitle file

Removes the file while the version sent as If-Match still names it, else 412 stale\_version. A VobSub .sub is listed but never deleted (422 format\_unsupported), since its .idx would be orphaned. A retry after a lost success answers 404 file\_missing.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Parameters of files.delete

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.delete

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of files.delete

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `GET /api/instances/{instance}/files/{name}` files.get

One subtitle file

A file beside a video as library.item.get lists it, with the version a change of it sends as If-Match.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of files.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |

Answers of files.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`FileDoc`](#shape-filedoc) |

Errors of files.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/files/{name}/render` files.render

Preview a timing as WebVTT

The file's cues under a proposed timing, as WebVTT for the 10-minute preview window starting at from\_ms, shifted so the window starts at 0; send the from\_ms of the instances.preview stream it overlays. Writes nothing. A POST because a piecewise timing does not fit a URL. The body is at most 256 KiB.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Request body\: JSON [`RenderRequest`](#shape-renderrequest)

Parameters of files.render

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.render

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`RenderDoc`](#shape-renderdoc) |

Errors of files.render

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/files/resync` files.resync

Sync up to 500 files

Starts one job that syncs each listed file and writes only verified results. A file that changed since is left alone. After a restart of subflux, or once a media folder that was away is back, a new job goes on with the files left\: the first one ends interrupted, and the new one has its id as scope. More than 500 files is invalid\_body with field code range at files. The body is at most 1 MiB, which holds 500 files with 255-byte names however the client escapes them.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Request body\: JSON [`ResyncRequest`](#shape-resyncrequest)

Parameters of files.resync

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.resync

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of files.resync

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`preview_range`](#errors), [`timing_invalid`](#errors), [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`job_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/instances/{instance}/files/{name}/sync` files.sync

Propose a sync

Starts, or returns, a sync job that tries to find a timing for the file and leaves the subtitle file untouched; jobs.proposal reads the result it retains.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Request body\: JSON [`SyncRequest`](#shape-syncrequest)

Parameters of files.sync

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.sync

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of files.sync

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`preview_range`](#errors), [`timing_invalid`](#errors), [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`job_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/instances/{instance}/files/{name}/timing` files.timing.save

Save a file's timing

Moves the cues of one subtitle file as you say, sending the file's version as If-Match. The original cues are kept, so a later timing starts from them and identity brings them back. A file subflux did not download becomes one it manages. A retry after a lost success answers 412 stale\_version although the edit landed\: reload the item. The body is at most 256 KiB.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Request body\: JSON [`TimingRequest`](#shape-timingrequest)

Parameters of files.timing.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.timing.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`FileDoc`](#shape-filedoc) |

Errors of files.timing.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`bad_body`](#errors), [`invalid_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/files/upload` files.upload

Upload a subtitle

Starts a download job that delivers a subtitle file or archive you send for one item, target and variant, through the archive caps, parsing and the timing match, numbered and pinned, labelled Uploaded by you. bytes is the file in base64, at most 10,000,000 bytes decoded; the body is at most 13,398,872 bytes. A resend with the same Idempotency-Key and body answers the same job.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Request body\: JSON [`UploadRequest`](#shape-uploadrequest)

Parameters of files.upload

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.upload

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of files.upload

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `history`

The record of subtitle deliveries and refusals.

### `GET /api/history` history.list

Download history

Delivery and refusal attempts, newest first, for the whole library, one root or one item, one page per call. An item of another root than the one named has no rows.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of history.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | query | no | string | | |
| `item` | query | no | string | | |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of history.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_HistoryDoc`](#shape-list_historydoc) |

Errors of history.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `instances`

One video file\: its searches, candidates, preview and manual locks.

### `POST /api/instances/{instance}/candidates` instances.candidates

Manual search for one target

Asks the providers for one target and answers up to 50 ranked candidates, each with a handle that candidates.download takes within 15 minutes. A POST because it spends provider quota.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Request body\: JSON [`CandidatesRequest`](#shape-candidatesrequest)

Parameters of instances.candidates

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of instances.candidates

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`CandidateList`](#shape-candidatelist) |

Errors of instances.candidates

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`target_unconfigured`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors) |

### `GET /api/instances/{instance}/labels` instances.labels

How the media servers label a video's subtitles

Asks every configured media server which subtitles it lists beside this video and under which names. A server has 5 seconds, and one that fails answers its error beside the others' labels.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of instances.labels

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |

Answers of instances.labels

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`LabelsDoc`](#shape-labelsdoc) |

Errors of instances.labels

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`instance_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

### `GET /api/instances/{instance}/preview` instances.preview

Video preview

Ten minutes of the video as fragmented MP4 from from\_ms, its timestamps starting at 0; ask again with a later from\_ms for what follows. For the timing editor\: send the same from\_ms to files.render. Each user streams one preview at a time\: opening another ends the previous one. A stream not read for 30 s ends\: reopen it at the playback position.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of instances.preview

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `from_ms` | query | no | integer | `0` to `86400000` | |

Answers of instances.preview

| Status | Answer |
| --- | --- |
| 200 OK | bytes of `video/mp4` |

Errors of instances.preview

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`preview_range`](#errors), [`timing_invalid`](#errors), [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`instance_unknown`](#errors), [`job_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`preview_replaced`](#errors), [`job_not_cancellable`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`video_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/search` instances.search

Search this video's missing subtitles now

Starts a search job for every configured target this video lacks.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Parameters of instances.search

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of instances.search

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of instances.search

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/instances/{instance}/locks/{target}/{variant}/set-lock` instances.set\_lock

Lock or unlock a target

Sets the manual lock on one target and variant of every item of a video file at once; a locked target is never searched or replaced. Setting the same value twice changes nothing.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Request body\: JSON [`LockRequest`](#shape-lockrequest)

Parameters of instances.set\_lock

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `target` | path | yes | string | | |
| `variant` | path | yes | [`SubtitleVariant`](#shape-subtitlevariant) | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of instances.set\_lock

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of instances.set\_lock

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`instance_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

## Area `jobs`

Background jobs\: their progress, results and cancellation.

### `POST /api/jobs/{id}/apply-proposal` jobs.apply\_proposal

Take a sync job's proposal

Writes the timing jobs.proposal shows into its file, for the job's starter, sending the version it shows as If-Match, while the file and its video are the ones the job looked at, else 412 stale\_version. A retry after a lost success answers 412 too\: reload the item.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Parameters of jobs.apply\_proposal

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `id` | path | yes | string | | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of jobs.apply\_proposal

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`FileDoc`](#shape-filedoc) |

Errors of jobs.apply\_proposal

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`proposal_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/jobs/{id}/cancel` jobs.cancel

Cancel a job

Asks a running job to stop; its starter or an admin may. Answers 200 with the job; status.get reports when it is Done.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Parameters of jobs.cancel

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `id` | path | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of jobs.cancel

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`JobDoc`](#shape-jobdoc) |

Errors of jobs.cancel

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`job_not_owned`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`job_unrecorded`](#errors) |

### `GET /api/jobs/{id}` jobs.get

One job

A job's state, progress and outcome, live or from its record, kept 24 hours after the job ends.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of jobs.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `id` | path | yes | string | | |

Answers of jobs.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`JobDoc`](#shape-jobdoc) |

Errors of jobs.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`job_unrecorded`](#errors) |

### `GET /api/jobs` jobs.list

List unfinished jobs

Every unfinished job, newest started first, a page at a time, at the published boot id and seq; status.get's unfinished counts them. A job that ends between pages drops out without shifting the rest; when nothing is left after a cursor, it answers the last page again.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of jobs.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of jobs.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`JobPage`](#shape-jobpage) |

Errors of jobs.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

### `GET /api/jobs/{id}/proposal` jobs.proposal

A sync job's proposal

The timing and outcome a finished files.sync job proposes, for its starter, kept 15 minutes.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Parameters of jobs.proposal

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `id` | path | yes | string | | |

Answers of jobs.proposal

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ProposalDoc`](#shape-proposaldoc) |

Errors of jobs.proposal

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`proposal_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`job_unrecorded`](#errors) |

## Area `languages`

The configured target languages and their variants.

### `GET /api/languages` languages.get

Configured languages

The targets with their variants and English names, and the close-variety switch; empty outside active mode.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Answers of languages.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`LanguagesDoc`](#shape-languagesdoc) |

Errors of languages.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `library`

The series and movies the sources report, their items and coverage.

### `GET /api/library/items/{key}` library.item.get

One item with its files

The root, the item, its languages, every subtitle file with provenance, timing, lock and If-Match version, and the embedded tracks. An item in several files answers one of them, the first unless instance names another, and lists them all. Outside active mode the files and tracks are null. When the files cannot be read, unread says why and the rest is answered.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of library.item.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `key` | path | yes | string | | |
| `instance` | query | no | string | | |

Answers of library.item.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ItemDoc`](#shape-itemdoc) |

Errors of library.item.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`item_unknown`](#errors), [`instance_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `GET /api/library/roots/{root}/items` library.items

List a root's items

The episodes or the movie of one root with coverage per configured target, one page per call.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of library.items

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of library.items

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_ItemRowDoc`](#shape-list_itemrowdoc) |

Errors of library.items

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

### `POST /api/library/roots/{root}/rescan` library.rescan

Refetch this root from its source

Starts a scan job for this root. A root with one owning source needs no source parameter; one owned by several needs source, else 409 source\_ambiguous lists them in its detail.

Access\: an API key with scope `operate`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `operate` or `api_key` (HTTP bearer) with scope `operate`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Parameters of library.rescan

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `source` | query | no | string | | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of library.rescan

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of library.rescan

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`source_unsupported`](#errors), [`bad_query`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`source_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`source_ambiguous`](#errors), [`not_lockable`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`scan_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`source_reloading`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/library/roots/{root}` library.root.get

One library root

A series or movie by key, as library.roots lists it.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of library.root.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |

Answers of library.root.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`RootDoc`](#shape-rootdoc) |

Errors of library.root.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/library/roots` library.roots

Find library roots

Series and movies by title, one page per call. Every condition narrows the list\: q is part of a title or of one of its other titles, whatever the case and the accents; kind is episode or movie; status is missing, substitute or locked, in target when that is given, else in any wanted language. sort=missing lists those that lack most first. A title whose place in that order changes between two pages can be left out or come twice. counts=true adds how many titles each kind and each status would leave with the rest of the query.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of library.roots

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | no | [`MediaKind`](#shape-mediakind) | | |
| `status` | query | no | [`Standing`](#shape-standing) | | |
| `target` | query | no | string | | |
| `q` | query | no | string | at most `256` bytes | |
| `sort` | query | no | [`RootSort`](#shape-rootsort) | | |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |
| `counts` | query | no | boolean | | |

Answers of library.roots

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`RootPage`](#shape-rootpage) |

Errors of library.roots

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

### `GET /api/library/unidentified` library.unidentified

List unidentified items

Items a source reports without an external id, which no search can serve, one page per call.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Parameters of library.unidentified

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of library.unidentified

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_UnidentifiedDoc`](#shape-list_unidentifieddoc) |

Errors of library.unidentified

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `media_servers`

The media servers subflux asks to refresh after a write.

### `GET /api/media-servers/all` media\_servers.all

Media servers

Each configured media server with its type and media\_server condition; empty outside active mode.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Answers of media\_servers.all

| Status | Answer |
| --- | --- |
| 200 OK | JSON array of [`MediaServerDoc`](#shape-mediaserverdoc) or null |

Errors of media\_servers.all

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `session`

Who the caller is and what mode subflux is in.

### `GET /api/session` session.get

Mode and caller

Answers every caller, anonymous included\: the setup mode, the signed-in principal with its effective scope, the sign-in button label, the version and the boot id. Admins also get the failed settings fields and the exposure warning. An account store failure answers 503 rather than reporting the caller signed out.

Access\: public\: no credential

Answers of session.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SessionDoc`](#shape-sessiondoc) |

Errors of session.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `settings`

The settings document\: reading, testing and saving it.

### `GET /api/settings` settings.get

Current settings

The settings document as JSON; every stored secret is null and its path listed in unchanged.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Answers of settings.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SettingsDoc`](#shape-settingsdoc) |

Errors of settings.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `PUT /api/settings` settings.save

Save settings

Validates, stores and activates the document, sending the revision settings.get answered as If-Match; a document saved since answers 412 stale\_version. Send a stored secret back as null with its path in unchanged to keep it. Sending a kept secret to a changed address needs a signed-in session. An API key cannot change the auth section. The body is at most 1 MiB.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; never by an API key. Actions\: `secret_retarget`.

Request body\: JSON [`SettingsSaveRequest`](#shape-settingssaverequest)

Parameters of settings.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SettingsSaved`](#shape-settingssaved) |

Errors of settings.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`activation_failed`](#errors), [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`settings_closing`](#errors) |

### `GET /api/settings/schemas` settings.schemas

Settings form schemas

The field schema of each source kind, media server kind and provider.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Answers of settings.schemas

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SchemasDoc`](#shape-schemasdoc) |

Errors of settings.schemas

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `POST /api/settings/test` settings.test

Test a connection

Asks the service of one unsaved source, media server or provider entry, or of the metadata section's TMDB token, whether it accepts the credentials, taking each null secret from the stored entry; ok false carries the service's message. Sending a kept secret to a changed address needs a signed-in session. The body is at most 1 MiB.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; never by an API key. Actions\: `secret_retarget`.

Request body\: JSON [`SettingsTestRequest`](#shape-settingstestrequest)

Parameters of settings.test

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.test

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`TestResult`](#shape-testresult) |

Errors of settings.test

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `sources`

The media sources subflux reads its library from.

### `GET /api/sources/all` sources.all

Media sources

Each configured source with its type, what it can do for each kind of title, and its condition if it has one; empty outside active mode.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Answers of sources.all

| Status | Answer |
| --- | --- |
| 200 OK | JSON array of [`SourceDoc`](#shape-sourcedoc) or null |

Errors of sources.all

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/sources/{source}/health` sources.health

Ping a source

Whether the source answers with its stored credentials, and the cause when it does not.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Parameters of sources.health

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |

Answers of sources.health

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SourceHealthDoc`](#shape-sourcehealthdoc) |

Errors of sources.health

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`source_unsupported`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`source_failed`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

### `GET /api/sources/{source}/root-folders` sources.root\_folders

A source's root folders

The source's root folder paths, for path mapping.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Parameters of sources.root\_folders

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |

Answers of sources.root\_folders

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`RootFoldersDoc`](#shape-rootfoldersdoc) |

Errors of sources.root\_folders

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`source_unsupported`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`source_failed`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

### `POST /api/sources/{source}/scan` sources.scan

Scan a source

Starts a full scan job of one source.

Access\: an API key with scope `admin`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `admin` or `api_key` (HTTP bearer) with scope `admin`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

Parameters of sources.scan

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sources.scan

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of sources.scan

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`source_unsupported`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`scan_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`source_reloading`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `status`

The published state\: jobs, conditions and provider health.

### `GET /api/status/codes/all` status.codes.all

Condition codes

Every condition code status.get may name, with its subject, level, urgency, facts and meaning, so a client meeting a code it does not know still learns how to rank and show it.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Answers of status.codes.all

| Status | Answer |
| --- | --- |
| 200 OK | JSON array of [`Code`](#shape-code) or null |

Errors of status.codes.all

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/status` status.get

Jobs, conditions and providers

The newest 50 jobs, newest started first, with the count of all that have not ended, the active conditions and each provider's health, at the boot id and seq they were read at.

Access\: an API key with scope `read`

Credentials\: `session` (cookie `__Host-sfx_session`) with scope `read` or `api_key` (HTTP bearer) with scope `read`

Answers of status.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`StatusDoc`](#shape-statusdoc) |

Errors of status.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Errors

Every error code

| Code | Status | No effect | Before lookup | Adapter | Body | Remediation |
| --- | --- | --- | --- | --- | --- | --- |
| `account_mismatch` | 409 | yes | yes | | [the error envelope](#the-error-envelope) | Another account is signed in on this server now; reload, then act again as that account or sign in again. |
| `activation_failed` | 500 | yes | no | | [the error envelope](#the-error-envelope) | The previous settings stay live; check the store condition, then save again. |
| `auth_https_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Resend the request over HTTPS. |
| `bad_body` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Fix the request body as the fields describe, then resend it. |
| `bad_query` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Fix the query parameters as the fields describe, then resend the request. |
| `body_too_large` | 413 | yes | yes | | [the error envelope](#the-error-envelope) | Send a smaller request body. |
| `candidate_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Search again\: a candidate handle lives 15 minutes and starts one download. |
| `cross_origin_refused` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Send the request from a page served by this server's own origin. |
| `cursor_invalid` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Read the list again from its first page, without a cursor. |
| `file_missing` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List the item again\: no subtitle of this name lies beside the video. |
| `file_unreadable` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Give subflux the right to read the file, or make it smaller than 16 MiB. |
| `format_unsupported` | 422 | yes | no | | [the error envelope](#the-error-envelope) | subflux reads SRT, ASS, SSA and WebVTT only. |
| `forwarded_proto_required` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Set the proxy to replace X-Forwarded-Proto with the scheme its client used, as exactly one field, and to take credentials only over its client's HTTPS. |
| `host_not_allowed` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Add this request's host name to server.allowed\_hosts, or use a host name it lists. |
| `http11_required` | 426 | yes | yes | | [the error envelope](#the-error-envelope) | Retry over HTTP/1.1 or HTTP/2. |
| `idempotency_credential_changed` | 409 | yes | no | | [the error envelope](#the-error-envelope) | This key's request was made under an earlier sign-in and was answered there. Check whether the action happened before doing it again. |
| `idempotency_in_flight` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Wait, then resend with the same Idempotency-Key to get the first request's answer. |
| `idempotency_key_invalid` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Send the key as a quoted string\: Idempotency-Key\: "\<key\>". |
| `idempotency_key_required` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Resend with an Idempotency-Key header\: Idempotency-Key\: "\<key\>". |
| `idempotency_key_reused` | 422 | yes | no | | [the error envelope](#the-error-envelope) | This key was used for a different request, or by this program before it was updated. Read what the first request did; then correct the request and resend it under its own key, or use a new key only for a different action. |
| `idempotency_key_unsupported` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Resend without the Idempotency-Key header; this endpoint does not take one. |
| `idempotency_store_full` | 503 | yes | yes | | [the error envelope](#the-error-envelope) | Retry after earlier requests on this account finish. |
| `if_match_invalid` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Send If-Match as the quoted tag a read of the row returned. |
| `if_match_required` | 428 | yes | yes | | [the error envelope](#the-error-envelope) | Read the row, then resend with If-Match set to the tag the read returned. |
| `instance_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Read the item document for its current instance id. |
| `internal_error` | 500 | no | no | | [the error envelope](#the-error-envelope) | The request may have run\: check its result before sending it again; if it fails again, report its request id. |
| `internal_not_run` | 500 | yes | yes | | [the error envelope](#the-error-envelope) | The server failed before running the request, and nothing ran. Retry it; if it fails again, report its request id. |
| `invalid_body` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Fix the fields the error names, then send the request again. |
| `invalid_path` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Check the path's values; nothing is served at them. |
| `item_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List a root's items at /api/library/roots/{root}/items. |
| `job_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for running jobs to finish\: every stored job record in your bound is unfinished. |
| `job_not_cancellable` | 409 | yes | no | | [the error envelope](#the-error-envelope) | The job has ended or cannot stop; read its outcome instead. |
| `job_not_owned` | 403 | yes | no | | [the error envelope](#the-error-envelope) | Only the job's starter or an admin can cancel it. |
| `job_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List jobs at /api/jobs; records are kept 24 hours after a job ends, or until you have 1,000 newer ones. |
| `job_unrecorded` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry after the Retry-After delay; the job record could not be stored, so nothing started. |
| `loopback_only` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Call this endpoint from the server's own host. |
| `media_denied` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Give the user subflux runs as the right to read and write the media folder, then retry. |
| `media_root_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry once the media root is mounted again; the media\_root condition names it. |
| `method_not_allowed` | 405 | no | no | | [the error envelope](#the-error-envelope) | Resend with a method the Allow header lists. |
| `non_canonical_path` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Resend the path exactly as the API documents it, with no empty, "." or ".." segment, written or percent-encoded, no percent-encoded "/" or "\\" inside a segment, and every byte but a letter, a digit and -.\_\~\!\$\&'()\*+,;=\:\@ percent-encoded. |
| `not_configured` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Finish setup in Settings, then retry. |
| `not_found` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Check the path; nothing is served at it. |
| `not_lockable` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Lock a configured target and variant that a file of this item serves. |
| `order_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry after the next scan\: the episode order cannot be placed until then, because its series' episode list cannot be read now or the item names two series. |
| `outcome_unknown` | 502 | no | no | | [the error envelope](#the-error-envelope) | The request may have run. Read its result before you send it again. |
| `outside_root` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Map the video's folder into a media root in the source's path mappings. |
| `person_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Do this from a signed-in session; an API key cannot. |
| `preview_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Close another preview, then retry. |
| `preview_range` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Seek within 0 to 24 hours. |
| `preview_replaced` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Nothing to do\: a newer preview from the same user replaced this one. |
| `proposal_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Propose the sync again\: a proposal is kept 15 minutes after its job ends, for its starter. |
| `rate_limited` | 429 | yes | yes | | [the error envelope](#the-error-envelope) | Wait for the Retry-After delay, then retry. |
| `root_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List roots at /api/library/roots. |
| `scan_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for this source's queued scans to start, then retry. |
| `sealing_key_unavailable` | 503 | yes | yes | | [the error envelope](#the-error-envelope) | Wait for the server's sealing key to load, then retry. |
| `search_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Retry once an earlier search's candidates expire, 15 minutes after it; too many candidate searches are held. |
| `settings_closing` | 503 | yes | no | | [the error envelope](#the-error-envelope) | subflux is shutting down; save again after it restarts. |
| `source_ambiguous` | 409 | yes | no | | [`Envelope.source_ambiguous`](#shape-envelopesource_ambiguous) | Name one of the sources its detail lists in the source query parameter. |
| `source_failed` | 502 | yes | no | | [the error envelope](#the-error-envelope) | Check the source's address and credentials; reason names the cause. |
| `source_reloading` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry in a few seconds; new settings are being applied to this source. |
| `source_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List sources at /api/sources/all. |
| `source_unsupported` | 400 | yes | no | | [the error envelope](#the-error-envelope) | This source does not serve that kind of root. |
| `stale_version` | 412 | yes | no | | [the error envelope](#the-error-envelope) | Read the row again, reapply the change, and resend with the new tag. |
| `store_damaged` | 503 | yes | no | | [the error envelope](#the-error-envelope) | The server cannot read its data. Restore a backup, then send the request again. |
| `store_full` | 507 | yes | no | | [the error envelope](#the-error-envelope) | The disk with the server's data is full. Free some space on it, then send the request again. |
| `store_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Wait for the server's data store to open, then retry. |
| `sync_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for queued sync jobs to finish, then retry. |
| `target_unconfigured` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Pick a target listed at /api/languages. |
| `timing_invalid` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Keep offsets within six hours, scale within 0.9 to 1.1, and segments contiguous from 0. |
| `unsupported_media_type` | 415 | yes | yes | | [the error envelope](#the-error-envelope) | Send the body as JSON, with Content-Type\: application/json. |
| `variant_unserved` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Pick a variant the target lists and the candidate's flags serve. |
| `video_gone` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Rescan the title\: its source still lists a video that is no longer there. |
| `video_unreadable` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Check that the video plays\: ffmpeg could not read it. |
| `wire_mismatch` | 409 | yes | yes | | [the error envelope](#the-error-envelope) | Reload the page, or update the program\: it was built for a version of the API this server does not have. |
| `write_pending` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry in a few seconds; a write to this file is finishing. |

## Shapes

### Shape `Agreement`

Type\: one of `"unknown"`, `"same"`, `"differs"`

### Shape `CandidateDoc`

An answer may carry members not listed here; a client ignores them.

Members of CandidateDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `automatic` | boolean | yes | |
| `class` | [`LanguageClass`](#shape-languageclass) | yes | |
| `closeness` | [`LanguageCloseness`](#shape-languagecloseness) | yes | |
| `covers` | array of [`NumberingDoc`](#shape-numberingdoc) or null | yes | |
| `facts` | [`FactsDoc`](#shape-factsdoc) | yes | |
| `fit` | [`Fit`](#shape-fit) | yes | |
| `flags` | [`FlagsDoc`](#shape-flagsdoc) | yes | |
| `handle` | string | yes | |
| `lang` | string | yes | |
| `lang_name` | string | yes | |
| `machine_translated` | boolean | yes | |
| `matched_by` | [`MatchedBy`](#shape-matchedby) | no | |
| `provider` | string | yes | |
| `reason` | string | yes | |
| `release` | string | yes | |
| `why_not` | [`WhyNot`](#shape-whynot) | yes | |

### Shape `CandidateList`

An answer may carry members not listed here; a client ignores them.

Members of CandidateList

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`CandidateDoc`](#shape-candidatedoc) or null | yes | |
| `providers` | array of [`ProviderAnswerDoc`](#shape-provideranswerdoc) or null | yes | |
| `until` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `CandidatesRequest`

A member not listed here is refused.

Members of CandidatesRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `target` | string | yes | |

### Shape `CloseNameDoc`

An answer may carry members not listed here; a client ignores them.

Members of CloseNameDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `class` | [`LanguageClass`](#shape-languageclass) | yes | |
| `closeness` | [`LanguageCloseness`](#shape-languagecloseness) | yes | |
| `name` | string | yes | |
| `tag` | string | yes | |

### Shape `Code`

An answer may carry members not listed here; a client ignores them.

Members of Code

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `facts` | array of [`FactSpec`](#shape-factspec) or null | yes | |
| `level` | [`Level`](#shape-level) | yes | |
| `meaning` | string | yes | |
| `name` | string | yes | |
| `seen` | boolean | yes | |
| `subject` | string | no | |
| `urgent` | boolean | yes | |

### Shape `Condition`

An answer may carry members not listed here; a client ignores them.

Members of Condition

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `facts` | [`Facts`](#shape-facts) | no | |
| `id` | string | yes | |
| `level` | [`Level`](#shape-level) | yes | |
| `seen` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `CopyDoc`

An answer may carry members not listed here; a client ignores them.

Members of CopyDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `instance` | string | yes | |
| `path` | string | yes | |
| `video_name` | string | yes | |

### Shape `Coverage`

Type\: one of `"missing"`, `"substitute"`, `"exact"`

### Shape `CoverageCountDoc`

An answer may carry members not listed here; a client ignores them.

Members of CoverageCountDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `exact` | integer | yes | `0` to `9007199254740991` |
| `items` | integer | yes | `0` to `9007199254740991` |
| `locked` | integer | yes | `0` to `9007199254740991` |
| `missing` | integer | yes | `0` to `9007199254740991` |
| `substitute` | integer | yes | `0` to `9007199254740991` |
| `target` | string | yes | |
| `target_name` | string | yes | |
| `unknown` | integer | yes | `0` to `9007199254740991` |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `CoverageDoc`

An answer may carry members not listed here; a client ignores them.

Members of CoverageDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `coverage` | [`Coverage`](#shape-coverage) | yes | |
| `last_refusal` | [`WhyNot`](#shape-whynot) | no | |
| `locked` | boolean | yes | |
| `target` | string | yes | |
| `target_name` | string | yes | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `CreditDoc`

An answer may carry members not listed here; a client ignores them.

Members of CreditDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `text` | string | yes | |
| `url` | string | yes | |

### Shape `DecisionDoc`

An answer may carry members not listed here; a client ignores them.

Members of DecisionDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `action` | [`TimingAction`](#shape-timingaction) | yes | |
| `skip` | [`TimingSkip`](#shape-timingskip) | yes | |

### Shape `DownloadRequest`

A member not listed here is refused.

Members of DownloadRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `handle` | string | yes | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `Envelope`

An answer may carry members not listed here; a client ignores them.

Members of Envelope

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `detail` | any JSON value | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.account_mismatch`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.account\_mismatch

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"account_mismatch"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.idempotency_credential_changed`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.idempotency\_credential\_changed

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"idempotency_credential_changed"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.idempotency_in_flight`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.idempotency\_in\_flight

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"idempotency_in_flight"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.job_not_cancellable`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.job\_not\_cancellable

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"job_not_cancellable"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.not_lockable`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.not\_lockable

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"not_lockable"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.source_ambiguous`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.source\_ambiguous

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"source_ambiguous"` | yes | |
| `detail` | [`SourceChoice`](#shape-sourcechoice) | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `Envelope.wire_mismatch`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.wire\_mismatch

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"wire_mismatch"` | yes | |
| `detail` | never sent | no | |
| `fields` | array of [`EnvelopeField`](#shape-envelopefield) | no | |
| `message` | string | yes | |
| `reason` | string | no | |
| `remediation` | string | yes | |
| `request_id` | string | yes | |
| `retry_after_ms` | integer | no | `0` to `9007199254740991` |
| `upstream` | [`Upstream`](#shape-upstream) | no | |

### Shape `EnvelopeField`

An answer may carry members not listed here; a client ignores them.

Members of EnvelopeField

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `message` | string | yes | |
| `path` | string | yes | |
| `range` | [`EnvelopeRange`](#shape-enveloperange) | no | |

### Shape `EnvelopeRange`

An answer may carry members not listed here; a client ignores them.

Members of EnvelopeRange

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `max` | integer | no | `-9007199254740991` to `9007199254740991` |
| `min` | integer | no | `-9007199254740991` to `9007199254740991` |
| `of` | [`RangeUnit`](#shape-rangeunit) | yes | |

### Shape `ExposureDoc`

An answer may carry members not listed here; a client ignores them.

Members of ExposureDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `last_seen` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `reasons` | array of [`ExposureReason`](#shape-exposurereason) or null | yes | |
| `since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `ExposureReason`

Type\: one of `"plain_http"`, `"no_trusted_proxies"`

### Shape `ExternalIDsDoc`

An answer may carry members not listed here; a client ignores them.

Members of ExternalIDsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `imdb` | integer | no | `0` to `9007199254740991` |
| `tmdb` | integer | no | `0` to `9007199254740991` |
| `tvdb` | integer | no | `0` to `9007199254740991` |

### Shape `FactKind`

Type\: one of `"number"`, `"text"`, `"instant"`

### Shape `FactSpec`

An answer may carry members not listed here; a client ignores them.

Members of FactSpec

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | [`FactKind`](#shape-factkind) | yes | |
| `meaning` | string | yes | |
| `name` | string | yes | |
| `optional` | boolean | no | |
| `reading` | boolean | no | |
| `values` | array of string | no | |

### Shape `Facts`

Type\: map of string to any JSON value

### Shape `FactsDoc`

An answer may carry members not listed here; a client ignores them.

Members of FactsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `cut` | [`Agreement`](#shape-agreement) | yes | |
| `episode_by_number` | boolean | yes | |
| `group` | [`Agreement`](#shape-agreement) | yes | |
| `hash` | boolean | yes | |
| `pre_release` | boolean | yes | |
| `rate` | [`Agreement`](#shape-agreement) | yes | |
| `season_pack` | boolean | yes | |
| `service` | [`Agreement`](#shape-agreement) | yes | |
| `source` | [`Agreement`](#shape-agreement) | yes | |

### Shape `FieldDoc`

An answer may carry members not listed here; a client ignores them.

Members of FieldDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `boot_only` | boolean | no | |
| `default` | string | no | |
| `enum` | array of string | no | |
| `help` | string | no | |
| `key` | string | yes | |
| `kind` | [`FieldKind`](#shape-fieldkind) | yes | |
| `label` | string | yes | |
| `max` | integer | no | `-9007199254740991` to `9007199254740991` |
| `min` | integer | no | `-9007199254740991` to `9007199254740991` |
| `required` | boolean | yes | |

### Shape `FieldErrorDoc`

An answer may carry members not listed here; a client ignores them.

Members of FieldErrorDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `message` | string | yes | |
| `path` | string | yes | |

### Shape `FieldKind`

Type\: one of `"string"`, `"secret"`, `"bool"`, `"int"`, `"duration_ms"`, `"enum"`, `"string_list"`

### Shape `FileDoc`

An answer may carry members not listed here; a client ignores them.

Members of FileDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `flags` | [`FlagsDoc`](#shape-flagsdoc) | yes | |
| `locked` | boolean | yes | |
| `managed` | boolean | yes | |
| `ordinal` | integer | no | `0` to `9007199254740991` |
| `provenance` | [`ProvenanceDoc`](#shape-provenancedoc) or null | yes | |
| `ref` | [`FileRefDoc`](#shape-filerefdoc) | yes | |
| `tag` | string | yes | |
| `tag_name` | string | yes | |
| `timing` | [`TimingWire`](#shape-timingwire) | no | |
| `unreadable` | boolean | no | |
| `version` | string | no | `18` to `37` bytes |

### Shape `FileRefDoc`

An answer may carry members not listed here; a client ignores them.

Members of FileRefDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `instance_id` | string | yes | |
| `name` | string | yes | `1` to `255` bytes |

### Shape `FileRefDocInput`

A member not listed here is refused.

Members of FileRefDocInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `instance_id` | string | yes | |
| `name` | string | yes | `1` to `255` bytes |

### Shape `Fit`

Type\: one of `"conflict"`, `"other"`, `"same_source"`, `"same_release"`, `"exact"`

### Shape `FlagsDoc`

An answer may carry members not listed here; a client ignores them.

Members of FlagsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `forced` | boolean | yes | |
| `hi` | boolean | yes | |

### Shape `FolderState`

Type\: one of `"outside"`, `"unavailable"`, `"found"`, `"missing"`

### Shape `HistoryDoc`

An answer may carry members not listed here; a client ignores them.

Members of HistoryDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `attempt` | integer | yes | `0` to `9007199254740991` |
| `delivered` | boolean | yes | |
| `instance` | string | no | |
| `items` | array of string or null | yes | |
| `provenance` | [`ProvenanceDoc`](#shape-provenancedoc) | yes | |
| `refusal` | string | yes | |
| `run` | string | yes | |
| `target` | string | yes | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `ItemDoc`

An answer may carry members not listed here; a client ignores them.

Members of ItemDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `audio_langs` | array of string or null | yes | |
| `copies` | array of [`CopyDoc`](#shape-copydoc) or null | yes | |
| `embedded` | array of [`TrackDoc`](#shape-trackdoc) or null | yes | |
| `files` | array of [`FileDoc`](#shape-filedoc) or null | yes | |
| `item` | [`ItemRowDoc`](#shape-itemrowdoc) | yes | |
| `length_ms` | integer | no | `0` to `3600000000` |
| `live` | boolean | yes | |
| `original_lang` | string | yes | |
| `root` | [`RootDoc`](#shape-rootdoc) | yes | |
| `unparsed` | array of string or null | yes | |
| `unread` | [`Unread`](#shape-unread) | no | |
| `unwritable` | boolean | yes | |
| `video_name` | string | no | |
| `writing` | array of string or null | yes | |

### Shape `ItemRowDoc`

An answer may carry members not listed here; a client ignores them.

Members of ItemRowDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `absolute` | integer | no | `0` to `9007199254740991` |
| `air_date` | string | no | |
| `coverage` | array of [`CoverageDoc`](#shape-coveragedoc) or null | yes | |
| `excluded` | boolean | yes | |
| `has_history` | boolean | yes | |
| `instance` | string | no | |
| `key` | string | yes | |
| `numbering` | [`NumberingDoc`](#shape-numberingdoc) | yes | |
| `title` | string | yes | |

### Shape `JobDoc`

An answer may carry members not listed here; a client ignores them.

Members of JobDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `cancellable` | boolean | yes | |
| `cause` | string | no | |
| `done` | integer | yes | `0` to `9007199254740991` |
| `ended` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `id` | string | yes | |
| `kind` | [`JobKind`](#shape-jobkind) | yes | |
| `outcome` | [`JobOutcome`](#shape-joboutcome) | yes | |
| `owner_id` | integer | yes | `-1` to `9007199254740991` |
| `phase` | string | yes | |
| `rev` | integer | yes | `0` to `9007199254740991` |
| `scope` | string | yes | |
| `source` | string | no | |
| `started` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `state` | [`JobState`](#shape-jobstate) | yes | |
| `total` | integer | yes | `0` to `9007199254740991` |

### Shape `JobKind`

Type\: one of `"scan"`, `"import"`, `"item_scan"`, `"download"`, `"sync"`, `"backup"`

### Shape `JobOutcome`

Type\: one of `"none"`, `"succeeded"`, `"failed"`, `"cancelled"`, `"partial"`, `"interrupted"`

### Shape `JobPage`

An answer may carry members not listed here; a client ignores them.

Members of JobPage

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `boot` | string | yes | |
| `items` | array of [`JobDoc`](#shape-jobdoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `seq` | integer | yes | `0` to `9007199254740991` |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `JobState`

Type\: one of `"queued"`, `"running"`, `"done"`

### Shape `LabelDoc`

An answer may carry members not listed here; a client ignores them.

Members of LabelDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `display` | string | yes | |
| `file` | string | yes | |
| `flags` | [`FlagsDoc`](#shape-flagsdoc) | yes | |
| `language_tag` | string | yes | |

### Shape `LabelsDoc`

An answer may carry members not listed here; a client ignores them.

Members of LabelsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `servers` | array of [`ServerLabelsDoc`](#shape-serverlabelsdoc) or null | yes | |

### Shape `LanguageClass`

Type\: one of `"exact"`, `"substitute"`, `"manual_only"`, `"unrelated"`

### Shape `LanguageCloseness`

Type\: one of `"identical"`, `"same_language"`, `"other_region"`, `"intelligible"`, `"other_script"`, `"unrelated"`

### Shape `LanguagesDoc`

An answer may carry members not listed here; a client ignores them.

Members of LanguagesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `close_varieties` | boolean | yes | |
| `names` | array of [`NameDoc`](#shape-namedoc) or null | yes | |
| `targets` | array of [`TargetDoc`](#shape-targetdoc) or null | yes | |

### Shape `Level`

Type\: one of `"problem"`, `"warning"`

### Shape `List_HistoryDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_HistoryDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`HistoryDoc`](#shape-historydoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_ItemRowDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_ItemRowDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`ItemRowDoc`](#shape-itemrowdoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_UnidentifiedDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_UnidentifiedDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`UnidentifiedDoc`](#shape-unidentifieddoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `LockRequest`

A member not listed here is refused.

Members of LockRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `locked` | boolean | yes | |

### Shape `MatchedBy`

Type\: one of `"title"`, `"id"`, `"hash"`

### Shape `MediaKind`

Type\: one of `"episode"`, `"movie"`

### Shape `MediaServerDoc`

An answer may carry members not listed here; a client ignores them.

Members of MediaServerDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `condition` | [`Condition`](#shape-condition) or null | yes | |
| `id` | string | yes | |
| `type` | string | yes | |

### Shape `NameDoc`

An answer may carry members not listed here; a client ignores them.

Members of NameDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `close` | array of [`CloseNameDoc`](#shape-closenamedoc) or null | yes | |
| `name` | string | yes | |
| `tag` | string | yes | |

### Shape `NumberingDoc`

An answer may carry members not listed here; a client ignores them.

Members of NumberingDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `episode` | integer | yes | `0` to `9007199254740991` |
| `scheme` | [`NumberingScheme`](#shape-numberingscheme) | yes | |
| `season` | integer | yes | `0` to `9007199254740991` |

### Shape `NumberingScheme`

Type\: one of `"none"`, `"tvdb"`, `"tmdb"`, `"imdb"`

### Shape `OutcomeDoc`

An answer may carry members not listed here; a client ignores them.

Members of OutcomeDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `confidence` | number | yes | |
| `decision` | [`DecisionDoc`](#shape-decisiondoc) | no | |
| `method` | [`TimingMethod`](#shape-timingmethod) | yes | |
| `offset_ms` | integer | yes | `-21600000` to `21600000` |
| `verdict` | [`TimingVerdict`](#shape-timingverdict) | yes | |

### Shape `PrincipalDoc`

An answer may carry members not listed here; a client ignores them.

Members of PrincipalDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `absolute_deadline` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `display_name` | string | no | |
| `idle_deadline` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `key_id` | integer | no | `0` to `9007199254740991` |
| `method` | string | yes | |
| `role` | string | yes | |
| `scope` | [`Scope`](#shape-scope) | yes | |
| `user_id` | integer | yes | `0` to `9007199254740991` |
| `username` | string | yes | |

### Shape `ProposalDoc`

An answer may carry members not listed here; a client ignores them.

Members of ProposalDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `file` | [`FileRefDoc`](#shape-filerefdoc) | yes | |
| `job` | string | yes | |
| `outcome` | [`OutcomeDoc`](#shape-outcomedoc) | yes | |
| `timing` | [`TimingWire`](#shape-timingwire) | yes | |
| `version` | string | yes | `18` to `37` bytes |

### Shape `ProvenanceDoc`

An answer may carry members not listed here; a client ignores them.

Members of ProvenanceDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `facts` | [`FactsDoc`](#shape-factsdoc) | yes | |
| `fit` | [`Fit`](#shape-fit) | no | |
| `machine_translated` | boolean | yes | |
| `manual` | boolean | yes | |
| `matched_by` | [`MatchedBy`](#shape-matchedby) | no | |
| `provider` | string | yes | |
| `release` | string | yes | |
| `timing` | [`OutcomeDoc`](#shape-outcomedoc) | no | |
| `uploaded` | boolean | yes | |

### Shape `ProviderAnswer`

Type\: one of `"answered"`, `"paused"`, `"disabled"`, `"failed"`, `"not_asked"`

### Shape `ProviderAnswerDoc`

An answer may carry members not listed here; a client ignores them.

Members of ProviderAnswerDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `answer` | [`ProviderAnswer`](#shape-provideranswer) | yes | |
| `cause` | string | no | |
| `count` | integer | no | `0` to `9007199254740991` |
| `credit` | [`CreditDoc`](#shape-creditdoc) | no | |
| `provider` | string | yes | |
| `until` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `ProviderDoc`

An answer may carry members not listed here; a client ignores them.

Members of ProviderDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `health` | [`ProviderHealth`](#shape-providerhealth) | yes | |
| `id` | string | yes | |
| `reason` | string | no | |
| `until` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `ProviderHealth`

Type\: one of `"ok"`, `"degraded"`, `"disabled"`

### Shape `RangeUnit`

Type\: one of `"value"`, `"characters"`, `"bytes"`, `"items"`

### Shape `RenderDoc`

An answer may carry members not listed here; a client ignores them.

Members of RenderDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `vtt` | string | yes | |

### Shape `RenderRequest`

A member not listed here is refused.

Members of RenderRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `from_ms` | integer | no | `0` to `86400000` |
| `timing` | [`TimingWireInput`](#shape-timingwireinput) | yes | |
| `version` | string | yes | `18` to `37` bytes |

### Shape `ResyncFile`

A member not listed here is refused.

Members of ResyncFile

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `ref` | [`FileRefDocInput`](#shape-filerefdocinput) | yes | |
| `version` | string | yes | `18` to `37` bytes |

### Shape `ResyncRequest`

A member not listed here is refused.

Members of ResyncRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `files` | array of [`ResyncFile`](#shape-resyncfile) | yes | `1` to `500` items |
| `method` | [`SyncMethod`](#shape-syncmethod) | yes | |

### Shape `RootCountsDoc`

An answer may carry members not listed here; a client ignores them.

Members of RootCountsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `locked` | integer | yes | `0` to `9007199254740991` |
| `missing` | integer | yes | `0` to `9007199254740991` |
| `movies` | integer | yes | `0` to `9007199254740991` |
| `series` | integer | yes | `0` to `9007199254740991` |
| `substitute` | integer | yes | `0` to `9007199254740991` |

### Shape `RootDoc`

An answer may carry members not listed here; a client ignores them.

Members of RootDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `alt_titles` | array of string or null | yes | |
| `counts` | array of [`CoverageCountDoc`](#shape-coveragecountdoc) or null | yes | |
| `external` | [`ExternalIDsDoc`](#shape-externalidsdoc) | yes | |
| `has_history` | boolean | yes | |
| `key` | string | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `link` | string | no | |
| `source` | string | yes | |
| `title` | string | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `RootFolderDoc`

An answer may carry members not listed here; a client ignores them.

Members of RootFolderDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `local` | string | yes | |
| `remote` | string | yes | |
| `state` | [`FolderState`](#shape-folderstate) | yes | |

### Shape `RootFoldersDoc`

An answer may carry members not listed here; a client ignores them.

Members of RootFoldersDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `folders` | array of [`RootFolderDoc`](#shape-rootfolderdoc) or null | yes | |

### Shape `RootPage`

An answer may carry members not listed here; a client ignores them.

Members of RootPage

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `counts` | [`RootCountsDoc`](#shape-rootcountsdoc) | no | |
| `items` | array of [`RootDoc`](#shape-rootdoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `RootSort`

Type\: one of `"title"`, `"missing"`

### Shape `SchemaDoc`

An answer may carry members not listed here; a client ignores them.

Members of SchemaDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `fields` | array of [`FieldDoc`](#shape-fielddoc) or null | yes | |
| `summary` | string | no | |
| `type` | string | yes | |

### Shape `SchemasDoc`

An answer may carry members not listed here; a client ignores them.

Members of SchemasDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `media_servers` | array of [`SchemaDoc`](#shape-schemadoc) or null | yes | |
| `providers` | array of [`SchemaDoc`](#shape-schemadoc) or null | yes | |
| `sections` | array of [`SectionSchemaDoc`](#shape-sectionschemadoc) or null | yes | |
| `sources` | array of [`SchemaDoc`](#shape-schemadoc) or null | yes | |

### Shape `Scope`

Type\: one of `"public"`, `"read"`, `"operate"`, `"admin"`

### Shape `SectionSchemaDoc`

An answer may carry members not listed here; a client ignores them.

Members of SectionSchemaDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `fields` | array of [`FieldDoc`](#shape-fielddoc) or null | yes | |
| `key` | string | yes | |

### Shape `SegmentDoc`

An answer may carry members not listed here; a client ignores them.

Members of SegmentDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `drop` | boolean | no | |
| `from_ms` | integer | yes | `0` to `86400000` |
| `offset_ms` | integer | yes | `-21600000` to `21600000` |
| `to_ms` | integer | yes | `0` to `86400000` |

### Shape `SegmentDocInput`

A member not listed here is refused.

Members of SegmentDocInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `drop` | boolean | no | |
| `from_ms` | integer | yes | `0` to `86400000` |
| `offset_ms` | integer | yes | `-21600000` to `21600000` |
| `to_ms` | integer | yes | `0` to `86400000` |

### Shape `ServerLabelsDoc`

An answer may carry members not listed here; a client ignores them.

Members of ServerLabelsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `error` | string | no | |
| `labels` | array of [`LabelDoc`](#shape-labeldoc) or null | yes | |
| `not_held` | boolean | no | |
| `server` | string | yes | |

### Shape `SessionDoc`

An answer may carry members not listed here; a client ignores them.

Members of SessionDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `boot` | string | yes | |
| `exposure` | [`ExposureDoc`](#shape-exposuredoc) | no | |
| `failure` | array of [`FieldErrorDoc`](#shape-fielderrordoc) | no | |
| `mode` | [`SettingsMode`](#shape-settingsmode) | yes | |
| `principal` | [`PrincipalDoc`](#shape-principaldoc) or null | yes | |
| `version` | string | yes | |

### Shape `SettingsDoc`

An answer may carry members not listed here; a client ignores them.

Members of SettingsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `diverged` | boolean | yes | |
| `document` | any JSON value | yes | |
| `failure` | array of [`FieldErrorDoc`](#shape-fielderrordoc) | no | |
| `mode` | [`SettingsMode`](#shape-settingsmode) | yes | |
| `revision` | string | yes | |
| `unchanged` | array of string or null | yes | unique items |

### Shape `SettingsMode`

Type\: one of `"unconfigured"`, `"failed"`, `"active"`

### Shape `SettingsSaveRequest`

A member not listed here is refused.

Members of SettingsSaveRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `document` | any JSON value | yes | |
| `unchanged` | array of string or null | yes | unique items |

### Shape `SettingsSaved`

An answer may carry members not listed here; a client ignores them.

Members of SettingsSaved

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `mode` | [`SettingsMode`](#shape-settingsmode) | yes | |
| `revision` | string | yes | |

### Shape `SettingsTestRequest`

A member not listed here is refused.

Members of SettingsTestRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `entry` | any JSON value | yes | |
| `section` | [`TestSection`](#shape-testsection) | yes | |
| `unchanged` | array of string or null | yes | unique items |

### Shape `SourceChoice`

An answer may carry members not listed here; a client ignores them.

Members of SourceChoice

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `sources` | array of string or null | yes | |

### Shape `SourceDoc`

An answer may carry members not listed here; a client ignores them.

Members of SourceDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `condition` | [`Condition`](#shape-condition) or null | yes | |
| `events` | boolean | yes | |
| `id` | string | yes | |
| `kinds` | array of [`SourceKindDoc`](#shape-sourcekinddoc) or null | yes | |
| `probed` | boolean | yes | |
| `tags` | boolean | yes | |
| `type` | string | yes | |

### Shape `SourceHealthDoc`

An answer may carry members not listed here; a client ignores them.

Members of SourceHealthDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `message` | string | no | |
| `ok` | boolean | yes | |

### Shape `SourceKindDoc`

An answer may carry members not listed here; a client ignores them.

Members of SourceKindDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `changes` | boolean | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `posters` | boolean | yes | |
| `rescan` | boolean | yes | |

### Shape `Standing`

Type\: one of `"missing"`, `"substitute"`, `"locked"`

### Shape `StatusDoc`

An answer may carry members not listed here; a client ignores them.

Members of StatusDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `boot` | string | yes | |
| `conditions` | array of [`Condition`](#shape-condition) or null | yes | |
| `jobs` | array of [`JobDoc`](#shape-jobdoc) or null | yes | |
| `providers` | array of [`ProviderDoc`](#shape-providerdoc) or null | yes | |
| `seq` | integer | yes | `0` to `9007199254740991` |
| `unfinished` | integer | yes | `0` to `9007199254740991` |

### Shape `SubtitleVariant`

Type\: one of `"standard"`, `"hi"`, `"forced"`

### Shape `SyncMethod`

Type\: one of `"reference"`, `"audio"`

### Shape `SyncRequest`

A member not listed here is refused.

Members of SyncRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `method` | [`SyncMethod`](#shape-syncmethod) | yes | |
| `version` | string | yes | `18` to `37` bytes |

### Shape `TargetDoc`

An answer may carry members not listed here; a client ignores them.

Members of TargetDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `name` | string | yes | |
| `tag` | string | yes | |
| `variants` | array of [`SubtitleVariant`](#shape-subtitlevariant) or null | yes | |

### Shape `TestResult`

An answer may carry members not listed here; a client ignores them.

Members of TestResult

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `message` | string | no | |
| `ok` | boolean | yes | |

### Shape `TestSection`

Type\: one of `"sources"`, `"media_servers"`, `"providers"`, `"metadata"`

### Shape `TimingAction`

Type\: one of `"skip"`, `"reference"`, `"reference_then_audio"`, `"rigid_reference"`

### Shape `TimingKind`

Type\: one of `"identity"`, `"shift"`, `"linear"`, `"piecewise"`

### Shape `TimingMethod`

Type\: one of `"none"`, `"reference"`, `"audio"`

### Shape `TimingRequest`

A member not listed here is refused.

Members of TimingRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `timing` | [`TimingWireInput`](#shape-timingwireinput) | yes | |

### Shape `TimingSkip`

Type\: one of `"none"`, `"hash"`, `"same_release"`, `"forced"`, `"disabled"`

### Shape `TimingVerdict`

Type\: one of `"trusted"`, `"verified"`, `"unverified"`

### Shape `TimingWire`

Type\: one of [`TimingWire.identity`](#shape-timingwireidentity), [`TimingWire.shift`](#shape-timingwireshift), [`TimingWire.linear`](#shape-timingwirelinear), [`TimingWire.piecewise`](#shape-timingwirepiecewise) by `kind`

### Shape `TimingWire.identity`

An answer may carry members not listed here; a client ignores them.

Members of TimingWire.identity

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"identity"` | yes | |

### Shape `TimingWire.linear`

An answer may carry members not listed here; a client ignores them.

Members of TimingWire.linear

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"linear"` | yes | |
| `offset_ms` | integer | yes | `-21600000` to `21600000` |
| `scale` | number | yes | |

### Shape `TimingWire.piecewise`

An answer may carry members not listed here; a client ignores them.

Members of TimingWire.piecewise

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"piecewise"` | yes | |
| `scale` | number | yes | |
| `segments` | array of [`SegmentDoc`](#shape-segmentdoc) | yes | `2` to `2048` items |

### Shape `TimingWire.shift`

An answer may carry members not listed here; a client ignores them.

Members of TimingWire.shift

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"shift"` | yes | |
| `ms` | integer | yes | `-21600000` to `21600000` |

### Shape `TimingWireInput`

Type\: one of [`TimingWireInput.identity`](#shape-timingwireinputidentity), [`TimingWireInput.shift`](#shape-timingwireinputshift), [`TimingWireInput.linear`](#shape-timingwireinputlinear), [`TimingWireInput.piecewise`](#shape-timingwireinputpiecewise) by `kind`

### Shape `TimingWireInput.identity`

A member not listed here is refused.

Members of TimingWireInput.identity

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"identity"` | yes | |

### Shape `TimingWireInput.linear`

A member not listed here is refused.

Members of TimingWireInput.linear

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"linear"` | yes | |
| `offset_ms` | integer | yes | `-21600000` to `21600000` |
| `scale` | number | yes | |

### Shape `TimingWireInput.piecewise`

A member not listed here is refused.

Members of TimingWireInput.piecewise

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"piecewise"` | yes | |
| `scale` | number | yes | |
| `segments` | array of [`SegmentDocInput`](#shape-segmentdocinput) | yes | `2` to `2048` items |

### Shape `TimingWireInput.shift`

A member not listed here is refused.

Members of TimingWireInput.shift

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `kind` | `"shift"` | yes | |
| `ms` | integer | yes | `-21600000` to `21600000` |

### Shape `TrackDoc`

An answer may carry members not listed here; a client ignores them.

Members of TrackDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `codec` | string | yes | |
| `flags` | [`FlagsDoc`](#shape-flagsdoc) | yes | |
| `ignored` | boolean | yes | |
| `index` | integer | yes | `0` to `9007199254740991` |
| `tag` | string | yes | |
| `title` | string | yes | |

### Shape `UnidentifiedDoc`

An answer may carry members not listed here; a client ignores them.

Members of UnidentifiedDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `item_title` | string | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `link` | string | no | |
| `numbering` | [`NumberingDoc`](#shape-numberingdoc) | no | |
| `others` | array of string or null | yes | |
| `reason` | [`UnidentifiedReason`](#shape-unidentifiedreason) | yes | |
| `source` | string | yes | |
| `title` | string | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `UnidentifiedReason`

Type\: one of `"none"`, `"no_id"`, `"scheme_unknown"`, `"no_number"`, `"order_unknown"`, `"not_in_catalogue"`, `"conflict"`, `"duplicate"`

### Shape `Unread`

Type\: one of `"video_gone"`, `"media_root_unavailable"`, `"outside_root"`, `"media_denied"`

### Shape `UploadRequest`

A member not listed here is refused.

Members of UploadRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `bytes` | string | yes | `4` to `13333336` bytes |
| `item` | string | yes | |
| `name` | string | yes | `1` to `255` bytes |
| `target` | string | yes | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `Upstream`

An answer may carry members not listed here; a client ignores them.

Members of Upstream

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `service` | string | yes | |
| `status` | integer | no | `100` to `599` |

### Shape `VersionAnswer`

An answer may carry members not listed here; a client ignores them.

Members of VersionAnswer

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api` | string | yes | |
| `app` | string | no | |

### Shape `WhyNot`

Type\: one of `"none"`, `"no_candidate"`, `"below_min_fit"`, `"different_cut"`, `"pre_release"`, `"language_manual_only"`, `"partial_coverage"`, `"format_unsupported"`, `"identity_unconfirmed"`, `"different_episode"`, `"episode_count"`, `"order_undetermined"`, `"file_undetermined"`, `"reference_unread"`

Generated by wiregen from the OpenAPI document of version `1.0`.
