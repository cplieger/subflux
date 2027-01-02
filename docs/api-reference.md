# subflux 1.0

Version\: `1.0`

- [Overview](#overview)
- [Shared concepts](#shared-concepts)
  - [The error envelope](#the-error-envelope)
  - [The wire version](#the-wire-version)
  - [Request ids](#request-ids)
  - [Accounts](#accounts)
  - [Request bodies](#request-bodies)
  - [Pages](#pages)
  - [Searching, sorting and counting a list](#searching-sorting-and-counting-a-list)
  - [Idempotency keys](#idempotency-keys)
  - [Tags and If-Match](#tags-and-if-match)
  - [Sending a write again](#sending-a-write-again)
  - [Conditional reads](#conditional-reads)
  - [Streams and live lists](#streams-and-live-lists)
  - [Caching, waits and HTTP versions](#caching-waits-and-http-versions)
  - [How the TypeScript client reads an answer](#how-the-typescript-client-reads-an-answer)
- [Area `backups`](#area-backups)
  - [`GET /api/backups/attempts/{attempt}` backups.attempts.get](#get-apibackupsattemptsattempt-backupsattemptsget) - Read how an attempt went
  - [`POST /api/backups/back` backups.back](#post-apibackupsback-backupsback) - Go back to an earlier state
  - [`GET /api/backups/folders` backups.folders](#get-apibackupsfolders-backupsfolders) - Read the folders to choose from
  - [`POST /api/backups/make` backups.make](#post-apibackupsmake-backupsmake) - Make a backup now
  - [`POST /api/backups/move` backups.move](#post-apibackupsmove-backupsmove) - Choose the folder for the backups
  - [`GET /api/backups/replaced` backups.replaced](#get-apibackupsreplaced-backupsreplaced) - Read the earlier states of the app
  - [`POST /api/backups/restore` backups.restore](#post-apibackupsrestore-backupsrestore) - Bring a backup back
  - [`GET /api/backups/runs` backups.runs](#get-apibackupsruns-backupsruns) - Read which backups there are
  - [`DELETE /api/backups/runs/{run}` backups.runs.delete](#delete-apibackupsrunsrun-backupsrunsdelete) - Delete a backup
  - [`POST /api/backups/settings` backups.settings](#post-apibackupssettings-backupssettings) - Bring back the settings of a backup alone
  - [`GET /api/backups/state` backups.state](#get-apibackupsstate-backupsstate) - Read how the backups stand
  - [`POST /api/backups/withdraw` backups.withdraw](#post-apibackupswithdraw-backupswithdraw) - Take back what waits for the restart
- [Area `candidates`](#area-candidates)
  - [`POST /api/candidates/download` candidates.download](#post-apicandidatesdownload-candidatesdownload) - Download a candidate
- [Area `document`](#area-document)
  - [`GET /.well-known/api-catalog` document.api\_catalog](#get-well-knownapi-catalog-documentapi_catalog) - Read the API catalog
  - [`GET /api/openapi.json` document.get](#get-apiopenapijson-documentget) - Read the API document
  - [`GET /api/reference` document.reference](#get-apireference-documentreference) - Read the API reference
  - [`GET /api/version` document.version](#get-apiversion-documentversion) - Read the API version
- [Area `ended_jobs`](#area-ended_jobs)
  - [`GET /api/ended-jobs` ended\_jobs.list](#get-apiended-jobs-ended_jobslist) - List ended jobs
- [Area `files`](#area-files)
  - [`POST /api/instances/{instance}/files/{name}/choose` files.choose](#post-apiinstancesinstancefilesnamechoose-fileschoose) - Say which file is subflux's own
  - [`GET /api/instances/{instance}/files/{name}/content` files.content](#get-apiinstancesinstancefilesnamecontent-filescontent) - A subtitle file itself
  - [`POST /api/instances/{instance}/files/{name}/correct-name` files.correct\_name](#post-apiinstancesinstancefilesnamecorrect-name-filescorrect_name) - Correct a file's name
  - [`DELETE /api/instances/{instance}/files/{name}` files.delete](#delete-apiinstancesinstancefilesname-filesdelete) - Delete a subtitle file
  - [`POST /api/files/delete-many` files.delete\_many](#post-apifilesdelete-many-filesdelete_many) - Delete up to 500 subtitle files
  - [`GET /api/instances/{instance}/files/{name}` files.get](#get-apiinstancesinstancefilesname-filesget) - One subtitle file
  - [`POST /api/instances/{instance}/files/{name}/never-again` files.never\_again](#post-apiinstancesinstancefilesnamenever-again-filesnever_again) - Delete a file for good
  - [`POST /api/instances/{instance}/files/{name}/render` files.render](#post-apiinstancesinstancefilesnamerender-filesrender) - Preview a timing as WebVTT
  - [`POST /api/files/resync` files.resync](#post-apifilesresync-filesresync) - Sync up to 500 files
  - [`POST /api/instances/{instance}/files/{name}/sync` files.sync](#post-apiinstancesinstancefilesnamesync-filessync) - Propose a sync
  - [`PUT /api/instances/{instance}/files/{name}/timing` files.timing.save](#put-apiinstancesinstancefilesnametiming-filestimingsave) - Save a file's timing
  - [`POST /api/instances/{instance}/files/upload` files.upload](#post-apiinstancesinstancefilesupload-filesupload) - Upload a subtitle
- [Area `history`](#area-history)
  - [`GET /api/history/days` history.days](#get-apihistorydays-historydays) - Download history by day
  - [`POST /api/history/{try}/fetch-again` history.fetch\_again](#post-apihistorytryfetch-again-historyfetch_again) - Fetch a subtitle of the history again
  - [`GET /api/history` history.list](#get-apihistory-historylist) - Download history
- [Area `instances`](#area-instances)
  - [`POST /api/instances/{instance}/candidates` instances.candidates](#post-apiinstancesinstancecandidates-instancescandidates) - Manual search for one target
  - [`GET /api/instances/{instance}/labels` instances.labels](#get-apiinstancesinstancelabels-instanceslabels) - How the media servers label a video's subtitles
  - [`POST /api/instances/{instance}/notify` instances.notify](#post-apiinstancesinstancenotify-instancesnotify) - Tell the media servers again
  - [`GET /api/instances/{instance}/preview` instances.preview](#get-apiinstancesinstancepreview-instancespreview) - Video preview
  - [`POST /api/instances/{instance}/search` instances.search](#post-apiinstancesinstancesearch-instancessearch) - Search this video's missing subtitles now
  - [`POST /api/instances/{instance}/locks/{target}/{variant}/set-lock` instances.set\_lock](#post-apiinstancesinstancelockstargetvariantset-lock-instancesset_lock) - Lock or unlock a target
  - [`GET /api/instances/{instance}/speech` instances.speech](#get-apiinstancesinstancespeech-instancesspeech) - When somebody speaks
- [Area `jobs`](#area-jobs)
  - [`POST /api/jobs/{id}/apply-proposal` jobs.apply\_proposal](#post-apijobsidapply-proposal-jobsapply_proposal) - Take a sync job's proposal
  - [`POST /api/jobs/{id}/cancel` jobs.cancel](#post-apijobsidcancel-jobscancel) - Cancel a job
  - [`GET /api/jobs/{id}/files` jobs.files](#get-apijobsidfiles-jobsfiles) - The files of a sync of many
  - [`GET /api/jobs/{id}` jobs.get](#get-apijobsid-jobsget) - One job
  - [`GET /api/jobs` jobs.list](#get-apijobs-jobslist) - List unfinished jobs
  - [`GET /api/jobs/{id}/proposal` jobs.proposal](#get-apijobsidproposal-jobsproposal) - A sync job's proposal
- [Area `languages`](#area-languages)
  - [`GET /api/languages` languages.get](#get-apilanguages-languagesget) - Configured languages
- [Area `library`](#area-library)
  - [`GET /api/library/roots/{root}/files` library.files](#get-apilibraryrootsrootfiles-libraryfiles) - List a root's subtitle files
  - [`GET /api/library/items/{key}` library.item.get](#get-apilibraryitemskey-libraryitemget) - One item with its files
  - [`GET /api/library/roots/{root}/items` library.items](#get-apilibraryrootsrootitems-libraryitems) - List a root's items
  - [`GET /api/library/roots/{root}/lacking` library.lacking](#get-apilibraryrootsrootlacking-librarylacking) - Count the videos a search would ask for
  - [`GET /api/library/roots/{root}/poster` library.poster](#get-apilibraryrootsrootposter-libraryposter) - A root's poster
  - [`POST /api/library/roots/{root}/rescan` library.rescan](#post-apilibraryrootsrootrescan-libraryrescan) - Refetch this root from its source
  - [`POST /api/library/roots/{root}/reset-languages` library.reset\_languages](#post-apilibraryrootsrootreset-languages-libraryreset_languages) - Give a title back to the rules
  - [`GET /api/library/roots/{root}` library.root.get](#get-apilibraryrootsroot-libraryrootget) - One library root
  - [`GET /api/library/roots` library.roots](#get-apilibraryroots-libraryroots) - Find library roots
  - [`POST /api/library/roots/{root}/search` library.search](#post-apilibraryrootsrootsearch-librarysearch) - Search a season's or a title's missing subtitles now
  - [`POST /api/library/roots/{root}/set-languages` library.set\_languages](#post-apilibraryrootsrootset-languages-libraryset_languages) - Give a title its own languages
  - [`POST /api/library/items/{key}/never-again/{id}/take-again` library.take\_again](#post-apilibraryitemskeynever-againidtake-again-librarytake_again) - Let a search take a subtitle again
  - [`GET /api/library/unidentified` library.unidentified](#get-apilibraryunidentified-libraryunidentified) - List unidentified items
- [Area `lists`](#area-lists)
  - [`GET /api/lists/live` lists.live](#get-apilistslive-listslive) - Hear when a list changes
  - [`GET /api/lists/now` lists.now](#get-apilistsnow-listsnow) - Ask at which version lists are
- [Area `media_servers`](#area-media_servers)
  - [`POST /api/media-servers` media\_servers.create](#post-apimedia-servers-media_serverscreate) - Add a media server
  - [`DELETE /api/media-servers/{server}` media\_servers.delete](#delete-apimedia-serversserver-media_serversdelete) - Remove a media server
  - [`GET /api/media-servers/{server}` media\_servers.get](#get-apimedia-serversserver-media_serversget) - How a media server is set up
  - [`GET /api/media-servers` media\_servers.list](#get-apimedia-servers-media_serverslist) - Media servers
  - [`PUT /api/media-servers/{server}` media\_servers.save](#put-apimedia-serversserver-media_serverssave) - Change a media server
  - [`POST /api/media-servers/test` media\_servers.test](#post-apimedia-serverstest-media_serverstest) - Try a media server
- [Area `reach`](#area-reach)
  - [`GET /api/reach/exposure` reach.exposure](#get-apireachexposure-reachexposure) - Whether strangers reach subflux unprotected
- [Area `readiness`](#area-readiness)
  - [`GET /api/readiness` readiness.get](#get-apireadiness-readinessget) - What is still missing
- [Area `releases`](#area-releases)
  - [`GET /api/releases/compare` releases.compare](#get-apireleasescompare-releasescompare) - Compare two release names
- [Area `rounds`](#area-rounds)
  - [`POST /api/rounds/{round}/drop` rounds.drop](#post-apiroundsrounddrop-roundsdrop) - Drop the rest of a round
  - [`GET /api/rounds` rounds.list](#get-apirounds-roundslist) - List the rounds of searches
- [Area `searches`](#area-searches)
  - [`GET /api/searches` searches.get](#get-apisearches-searchesget) - The searches from the line
  - [`POST /api/searches/pause` searches.pause](#post-apisearchespause-searchespause) - Halt the searches
  - [`POST /api/searches/resume` searches.resume](#post-apisearchesresume-searchesresume) - Let the searches go on
- [Area `settings`](#area-settings)
  - [`GET /api/settings/backups` settings.backups.get](#get-apisettingsbackups-settingsbackupsget) - Read the settings Backups
  - [`PUT /api/settings/backups` settings.backups.save](#put-apisettingsbackups-settingsbackupssave) - Save the settings Backups
  - [`POST /api/settings/backups/check` settings.backups.save.check](#post-apisettingsbackupscheck-settingsbackupssavecheck) - Check settings.backups.save
  - [`GET /api/settings/changes` settings.changes](#get-apisettingschanges-settingschanges) - Page through the history of the settings
  - [`POST /api/settings/confirm` settings.confirm](#post-apisettingsconfirm-settingsconfirm) - Say that the settings are right
  - [`GET /api/settings/embedded_subtitles` settings.embedded\_subtitles.get](#get-apisettingsembedded_subtitles-settingsembedded_subtitlesget) - Read the settings Subtitles inside a video
  - [`PUT /api/settings/embedded_subtitles` settings.embedded\_subtitles.save](#put-apisettingsembedded_subtitles-settingsembedded_subtitlessave) - Save the settings Subtitles inside a video
  - [`POST /api/settings/embedded_subtitles/check` settings.embedded\_subtitles.save.check](#post-apisettingsembedded_subtitlescheck-settingsembedded_subtitlessavecheck) - Check settings.embedded\_subtitles.save
  - [`GET /api/settings/export` settings.export](#get-apisettingsexport-settingsexport) - Take the settings away as a file
  - [`GET /api/settings/general` settings.general.get](#get-apisettingsgeneral-settingsgeneralget) - Read the settings General
  - [`PUT /api/settings/general` settings.general.save](#put-apisettingsgeneral-settingsgeneralsave) - Save the settings General
  - [`POST /api/settings/general/check` settings.general.save.check](#post-apisettingsgeneralcheck-settingsgeneralsavecheck) - Check settings.general.save
  - [`POST /api/settings/import` settings.import](#post-apisettingsimport-settingsimport) - Bring a file of settings in
  - [`POST /api/settings/import/check` settings.import.check](#post-apisettingsimportcheck-settingsimportcheck) - Say what a file of settings would change
  - [`GET /api/settings/languages` settings.languages.get](#get-apisettingslanguages-settingslanguagesget) - Read the settings Languages
  - [`PUT /api/settings/languages` settings.languages.save](#put-apisettingslanguages-settingslanguagessave) - Save the settings Languages
  - [`POST /api/settings/languages/check` settings.languages.save.check](#post-apisettingslanguagescheck-settingslanguagessavecheck) - Check settings.languages.save
  - [`GET /api/settings/log` settings.log.get](#get-apisettingslog-settingslogget) - Read the settings Log
  - [`PUT /api/settings/log` settings.log.save](#put-apisettingslog-settingslogsave) - Save the settings Log
  - [`POST /api/settings/log/check` settings.log.save.check](#post-apisettingslogcheck-settingslogsavecheck) - Check settings.log.save
  - [`GET /api/settings/metadata` settings.metadata.get](#get-apisettingsmetadata-settingsmetadataget) - Read the settings Episode lists
  - [`PUT /api/settings/metadata` settings.metadata.save](#put-apisettingsmetadata-settingsmetadatasave) - Save the settings Episode lists
  - [`POST /api/settings/metadata/check` settings.metadata.save.check](#post-apisettingsmetadatacheck-settingsmetadatasavecheck) - Check settings.metadata.save
  - [`POST /api/settings/metadata/test` settings.metadata.test](#post-apisettingsmetadatatest-settingsmetadatatest) - Try the TMDB token
  - [`GET /api/settings/post_processing` settings.post\_processing.get](#get-apisettingspost_processing-settingspost_processingget) - Read the settings Clean-up of subtitles
  - [`PUT /api/settings/post_processing` settings.post\_processing.save](#put-apisettingspost_processing-settingspost_processingsave) - Save the settings Clean-up of subtitles
  - [`POST /api/settings/post_processing/check` settings.post\_processing.save.check](#post-apisettingspost_processingcheck-settingspost_processingsavecheck) - Check settings.post\_processing.save
  - [`GET /api/settings/scan` settings.scan.get](#get-apisettingsscan-settingsscanget) - Read the settings Timetable
  - [`PUT /api/settings/scan` settings.scan.save](#put-apisettingsscan-settingsscansave) - Save the settings Timetable
  - [`POST /api/settings/scan/check` settings.scan.save.check](#post-apisettingsscancheck-settingsscansavecheck) - Check settings.scan.save
  - [`GET /api/settings/search` settings.search.get](#get-apisettingssearch-settingssearchget) - Read the settings Search
  - [`PUT /api/settings/search` settings.search.save](#put-apisettingssearch-settingssearchsave) - Save the settings Search
  - [`POST /api/settings/search/check` settings.search.save.check](#post-apisettingssearchcheck-settingssearchsavecheck) - Check settings.search.save
  - [`GET /api/settings/sections` settings.sections](#get-apisettingssections-settingssections) - List the sections of the settings
  - [`GET /api/settings/timing` settings.timing.get](#get-apisettingstiming-settingstimingget) - Read the settings Timing
  - [`PUT /api/settings/timing` settings.timing.save](#put-apisettingstiming-settingstimingsave) - Save the settings Timing
  - [`POST /api/settings/timing/check` settings.timing.save.check](#post-apisettingstimingcheck-settingstimingsavecheck) - Check settings.timing.save
- [Area `signin`](#area-signin)
  - [`GET /api/signin/changes` signin.changes](#get-apisigninchanges-signinchanges) - Page through the history of the settings
  - [`GET /api/signin/export` signin.export](#get-apisigninexport-signinexport) - Take the settings away as a file
  - [`POST /api/signin/import` signin.import](#post-apisigninimport-signinimport) - Bring a file of settings in
  - [`GET /api/signin/reach` signin.reach.get](#get-apisigninreach-signinreachget) - Read the settings How subflux is reached
  - [`PUT /api/signin/reach` signin.reach.save](#put-apisigninreach-signinreachsave) - Save the settings How subflux is reached
  - [`POST /api/signin/reach/check` signin.reach.save.check](#post-apisigninreachcheck-signinreachsavecheck) - Check signin.reach.save
  - [`GET /api/signin/sections` signin.sections](#get-apisigninsections-signinsections) - List the sections of the settings
  - [`GET /api/signin/sign_in` signin.sign\_in.get](#get-apisigninsign_in-signinsign_inget) - Read the settings Sign-in
  - [`PUT /api/signin/sign_in` signin.sign\_in.save](#put-apisigninsign_in-signinsign_insave) - Save the settings Sign-in
  - [`POST /api/signin/sign_in/check` signin.sign\_in.save.check](#post-apisigninsign_incheck-signinsign_insavecheck) - Check signin.sign\_in.save
  - [`GET /api/signin/single_sign_on` signin.single\_sign\_on.get](#get-apisigninsingle_sign_on-signinsingle_sign_onget) - Read the settings Single sign-on
  - [`PUT /api/signin/single_sign_on` signin.single\_sign\_on.save](#put-apisigninsingle_sign_on-signinsingle_sign_onsave) - Save the settings Single sign-on
  - [`POST /api/signin/single_sign_on/check` signin.single\_sign\_on.save.check](#post-apisigninsingle_sign_oncheck-signinsingle_sign_onsavecheck) - Check signin.single\_sign\_on.save
- [Area `sites`](#area-sites)
  - [`GET /api/sites/{site}` sites.get](#get-apisitessite-sitesget) - How a site is set up
  - [`GET /api/sites` sites.list](#get-apisites-siteslist) - Subtitle sites
  - [`POST /api/sites/{site}/resume` sites.resume](#post-apisitessiteresume-sitesresume) - End a site's rest
  - [`PUT /api/sites/{site}` sites.save](#put-apisitessite-sitessave) - Change a site
  - [`POST /api/sites/{site}/test` sites.test](#post-apisitessitetest-sitestest) - Try a site
- [Area `sources`](#area-sources)
  - [`POST /api/sources` sources.create](#post-apisources-sourcescreate) - Add a source
  - [`DELETE /api/sources/{source}` sources.delete](#delete-apisourcessource-sourcesdelete) - Remove a source
  - [`GET /api/sources/{source}` sources.get](#get-apisourcessource-sourcesget) - How a source is set up
  - [`GET /api/sources` sources.list](#get-apisources-sourceslist) - Media sources
  - [`GET /api/sources/{source}/root-folders` sources.root\_folders](#get-apisourcessourceroot-folders-sourcesroot_folders) - A source's root folders
  - [`PUT /api/sources/{source}` sources.save](#put-apisourcessource-sourcessave) - Change a source
  - [`POST /api/sources/{source}/scan` sources.scan](#post-apisourcessourcescan-sourcesscan) - Scan a source
  - [`POST /api/sources/test` sources.test](#post-apisourcestest-sourcestest) - Try a source
- [Area `status`](#area-status)
  - [`GET /api/status/codes/all` status.codes.all](#get-apistatuscodesall-statuscodesall) - Condition codes
  - [`GET /api/status` status.get](#get-apistatus-statusget) - Jobs, conditions and sites
- [Errors](#errors)
- [Shapes](#shapes)
  - [Shape `AddedDoc`](#shape-addeddoc)
  - [Shape `Agreement`](#shape-agreement)
  - [Shape `AskState`](#shape-askstate)
  - [Shape `AttemptRefusal`](#shape-attemptrefusal)
  - [Shape `BackupAsked`](#shape-backupasked)
  - [Shape `BackupAttempt`](#shape-backupattempt)
  - [Shape `BackupBack`](#shape-backupback)
  - [Shape `BackupChange`](#shape-backupchange)
  - [Shape `BackupCondition`](#shape-backupcondition)
  - [Shape `BackupFile`](#shape-backupfile)
  - [Shape `BackupFolder`](#shape-backupfolder)
  - [Shape `BackupFolders`](#shape-backupfolders)
  - [Shape `BackupMove`](#shape-backupmove)
  - [Shape `BackupOutcome`](#shape-backupoutcome)
  - [Shape `BackupPast`](#shape-backuppast)
  - [Shape `BackupRefused`](#shape-backuprefused)
  - [Shape `BackupReplaced`](#shape-backupreplaced)
  - [Shape `BackupReplacer`](#shape-backupreplacer)
  - [Shape `BackupRestore`](#shape-backuprestore)
  - [Shape `BackupRun`](#shape-backuprun)
  - [Shape `BackupRuns`](#shape-backupruns)
  - [Shape `BackupSettings`](#shape-backupsettings)
  - [Shape `BackupSettingsInput`](#shape-backupsettingsinput)
  - [Shape `BackupState`](#shape-backupstate)
  - [Shape `BackupTrouble`](#shape-backuptrouble)
  - [Shape `BackupWhy`](#shape-backupwhy)
  - [Shape `BarredDoc`](#shape-barreddoc)
  - [Shape `CandidateDoc`](#shape-candidatedoc)
  - [Shape `CandidateList`](#shape-candidatelist)
  - [Shape `CandidatesRequest`](#shape-candidatesrequest)
  - [Shape `Change`](#shape-change)
  - [Shape `ChangedTable`](#shape-changedtable)
  - [Shape `Checked`](#shape-checked)
  - [Shape `CheckedField`](#shape-checkedfield)
  - [Shape `CheckedFile`](#shape-checkedfile)
  - [Shape `CheckedWarning`](#shape-checkedwarning)
  - [Shape `ChooseFileRequest`](#shape-choosefilerequest)
  - [Shape `ClaimantDoc`](#shape-claimantdoc)
  - [Shape `CleanUpSettings`](#shape-cleanupsettings)
  - [Shape `CleanUpSettingsInput`](#shape-cleanupsettingsinput)
  - [Shape `ClientSecret`](#shape-clientsecret)
  - [Shape `CloseNameDoc`](#shape-closenamedoc)
  - [Shape `ClosedValue`](#shape-closedvalue)
  - [Shape `Code`](#shape-code)
  - [Shape `CompareDoc`](#shape-comparedoc)
  - [Shape `Condition`](#shape-condition)
  - [Shape `ConditionCode`](#shape-conditioncode)
  - [Shape `CopyDoc`](#shape-copydoc)
  - [Shape `Coverage`](#shape-coverage)
  - [Shape `CoverageCountDoc`](#shape-coveragecountdoc)
  - [Shape `CoverageDoc`](#shape-coveragedoc)
  - [Shape `CreditDoc`](#shape-creditdoc)
  - [Shape `DayTallyDoc`](#shape-daytallydoc)
  - [Shape `DecisionDoc`](#shape-decisiondoc)
  - [Shape `DeleteFilesRequest`](#shape-deletefilesrequest)
  - [Shape `DeletedFileDoc`](#shape-deletedfiledoc)
  - [Shape `DeletedFilesDoc`](#shape-deletedfilesdoc)
  - [Shape `DownloadRequest`](#shape-downloadrequest)
  - [Shape `Effect`](#shape-effect)
  - [Shape `EmbeddedSettings`](#shape-embeddedsettings)
  - [Shape `EmbeddedSettingsInput`](#shape-embeddedsettingsinput)
  - [Shape `Envelope`](#shape-envelope)
  - [Shape `Envelope.account_mismatch`](#shape-envelopeaccount_mismatch)
  - [Shape `Envelope.idempotency_credential_changed`](#shape-envelopeidempotency_credential_changed)
  - [Shape `Envelope.idempotency_in_flight`](#shape-envelopeidempotency_in_flight)
  - [Shape `Envelope.job_not_cancellable`](#shape-envelopejob_not_cancellable)
  - [Shape `Envelope.not_fetched`](#shape-envelopenot_fetched)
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
  - [Shape `Fault`](#shape-fault)
  - [Shape `FileAt`](#shape-fileat)
  - [Shape `FileDoc`](#shape-filedoc)
  - [Shape `FileRefDoc`](#shape-filerefdoc)
  - [Shape `FileRefDocInput`](#shape-filerefdocinput)
  - [Shape `Fit`](#shape-fit)
  - [Shape `FlagsDoc`](#shape-flagsdoc)
  - [Shape `FolderState`](#shape-folderstate)
  - [Shape `GeneralSettings`](#shape-generalsettings)
  - [Shape `GeneralSettingsInput`](#shape-generalsettingsinput)
  - [Shape `HistoryDaysDoc`](#shape-historydaysdoc)
  - [Shape `HistoryDoc`](#shape-historydoc)
  - [Shape `Imported`](#shape-imported)
  - [Shape `ItemDoc`](#shape-itemdoc)
  - [Shape `ItemFilesDoc`](#shape-itemfilesdoc)
  - [Shape `ItemRowDoc`](#shape-itemrowdoc)
  - [Shape `JobDoc`](#shape-jobdoc)
  - [Shape `JobFileDoc`](#shape-jobfiledoc)
  - [Shape `JobFilesDoc`](#shape-jobfilesdoc)
  - [Shape `JobKind`](#shape-jobkind)
  - [Shape `JobOutcome`](#shape-joboutcome)
  - [Shape `JobPage`](#shape-jobpage)
  - [Shape `JobState`](#shape-jobstate)
  - [Shape `KeyState`](#shape-keystate)
  - [Shape `LabelDoc`](#shape-labeldoc)
  - [Shape `LabelsDoc`](#shape-labelsdoc)
  - [Shape `LackingDoc`](#shape-lackingdoc)
  - [Shape `LanguageClass`](#shape-languageclass)
  - [Shape `LanguageCloseness`](#shape-languagecloseness)
  - [Shape `LanguageSettings`](#shape-languagesettings)
  - [Shape `LanguageSettingsInput`](#shape-languagesettingsinput)
  - [Shape `LanguagesDoc`](#shape-languagesdoc)
  - [Shape `Level`](#shape-level)
  - [Shape `List_Change`](#shape-list_change)
  - [Shape `List_HistoryDoc`](#shape-list_historydoc)
  - [Shape `List_ItemFilesDoc`](#shape-list_itemfilesdoc)
  - [Shape `List_ItemRowDoc`](#shape-list_itemrowdoc)
  - [Shape `List_JobDoc`](#shape-list_jobdoc)
  - [Shape `List_MediaServerDoc`](#shape-list_mediaserverdoc)
  - [Shape `List_RoundDoc`](#shape-list_rounddoc)
  - [Shape `List_SiteDoc`](#shape-list_sitedoc)
  - [Shape `List_SourceDoc`](#shape-list_sourcedoc)
  - [Shape `List_UnidentifiedDoc`](#shape-list_unidentifieddoc)
  - [Shape `ListsWord`](#shape-listsword)
  - [Shape `LockRequest`](#shape-lockrequest)
  - [Shape `LogFormat`](#shape-logformat)
  - [Shape `LogLevel`](#shape-loglevel)
  - [Shape `LogOrder`](#shape-logorder)
  - [Shape `LogSettings`](#shape-logsettings)
  - [Shape `LogSettingsInput`](#shape-logsettingsinput)
  - [Shape `MatchedBy`](#shape-matchedby)
  - [Shape `MediaKind`](#shape-mediakind)
  - [Shape `MediaServerDoc`](#shape-mediaserverdoc)
  - [Shape `MetadataSettings`](#shape-metadatasettings)
  - [Shape `MetadataSettingsInput`](#shape-metadatasettingsinput)
  - [Shape `NameDoc`](#shape-namedoc)
  - [Shape `NoSecrets`](#shape-nosecrets)
  - [Shape `NumberingDoc`](#shape-numberingdoc)
  - [Shape `NumberingScheme`](#shape-numberingscheme)
  - [Shape `Options`](#shape-options)
  - [Shape `OptionsInput`](#shape-optionsinput)
  - [Shape `OrderDoc`](#shape-orderdoc)
  - [Shape `OutcomeDoc`](#shape-outcomedoc)
  - [Shape `PathMappingDoc`](#shape-pathmappingdoc)
  - [Shape `PathMappingDocInput`](#shape-pathmappingdocinput)
  - [Shape `ProposalDoc`](#shape-proposaldoc)
  - [Shape `ProvenanceDoc`](#shape-provenancedoc)
  - [Shape `ProviderAnswer`](#shape-provideranswer)
  - [Shape `ProviderHealth`](#shape-providerhealth)
  - [Shape `RangeUnit`](#shape-rangeunit)
  - [Shape `ReachSettings`](#shape-reachsettings)
  - [Shape `ReachSettingsInput`](#shape-reachsettingsinput)
  - [Shape `Readiness`](#shape-readiness)
  - [Shape `ReadinessDoc`](#shape-readinessdoc)
  - [Shape `RefusalDoc`](#shape-refusaldoc)
  - [Shape `RenderDoc`](#shape-renderdoc)
  - [Shape `RenderRequest`](#shape-renderrequest)
  - [Shape `ResyncRequest`](#shape-resyncrequest)
  - [Shape `RootDoc`](#shape-rootdoc)
  - [Shape `RootFolderDoc`](#shape-rootfolderdoc)
  - [Shape `RootFoldersDoc`](#shape-rootfoldersdoc)
  - [Shape `RootPage`](#shape-rootpage)
  - [Shape `RootSort`](#shape-rootsort)
  - [Shape `RoundDoc`](#shape-rounddoc)
  - [Shape `Rule`](#shape-rule)
  - [Shape `RuleInput`](#shape-ruleinput)
  - [Shape `Save_BackupSettings_NoSecrets`](#shape-save_backupsettings_nosecrets)
  - [Shape `Save_CleanUpSettings_NoSecrets`](#shape-save_cleanupsettings_nosecrets)
  - [Shape `Save_EmbeddedSettings_NoSecrets`](#shape-save_embeddedsettings_nosecrets)
  - [Shape `Save_GeneralSettings_NoSecrets`](#shape-save_generalsettings_nosecrets)
  - [Shape `Save_LanguageSettings_NoSecrets`](#shape-save_languagesettings_nosecrets)
  - [Shape `Save_LogSettings_NoSecrets`](#shape-save_logsettings_nosecrets)
  - [Shape `Save_MetadataSettings_TokenSecret`](#shape-save_metadatasettings_tokensecret)
  - [Shape `Save_ReachSettings_NoSecrets`](#shape-save_reachsettings_nosecrets)
  - [Shape `Save_ScanSettings_NoSecrets`](#shape-save_scansettings_nosecrets)
  - [Shape `Save_SearchSettings_NoSecrets`](#shape-save_searchsettings_nosecrets)
  - [Shape `Save_SignInSettings_NoSecrets`](#shape-save_signinsettings_nosecrets)
  - [Shape `Save_SingleSignOnSettings_ClientSecret`](#shape-save_singlesignonsettings_clientsecret)
  - [Shape `Save_SiteSettings_SiteSecrets`](#shape-save_sitesettings_sitesecrets)
  - [Shape `Save_TimingSettings_NoSecrets`](#shape-save_timingsettings_nosecrets)
  - [Shape `Saved`](#shape-saved)
  - [Shape `ScanSettings`](#shape-scansettings)
  - [Shape `ScanSettingsInput`](#shape-scansettingsinput)
  - [Shape `SearchSettings`](#shape-searchsettings)
  - [Shape `SearchSettingsInput`](#shape-searchsettingsinput)
  - [Shape `SearchesDoc`](#shape-searchesdoc)
  - [Shape `SearchingDoc`](#shape-searchingdoc)
  - [Shape `SecretState`](#shape-secretstate)
  - [Shape `SectionEffect`](#shape-sectioneffect)
  - [Shape `SectionLoss`](#shape-sectionloss)
  - [Shape `SectionState`](#shape-sectionstate)
  - [Shape `Sections`](#shape-sections)
  - [Shape `SegmentDoc`](#shape-segmentdoc)
  - [Shape `SegmentDocInput`](#shape-segmentdocinput)
  - [Shape `ServerAddRequest`](#shape-serveraddrequest)
  - [Shape `ServerLabelsDoc`](#shape-serverlabelsdoc)
  - [Shape `ServerSaveRequest`](#shape-serversaverequest)
  - [Shape `ServerSettingsDoc`](#shape-serversettingsdoc)
  - [Shape `ServerTestRequest`](#shape-servertestrequest)
  - [Shape `ServerType`](#shape-servertype)
  - [Shape `SettingsOf`](#shape-settingsof)
  - [Shape `SignInSettings`](#shape-signinsettings)
  - [Shape `SignInSettingsInput`](#shape-signinsettingsinput)
  - [Shape `SingleSignOnSettings`](#shape-singlesignonsettings)
  - [Shape `SingleSignOnSettingsInput`](#shape-singlesignonsettingsinput)
  - [Shape `SiteAnswerDoc`](#shape-siteanswerdoc)
  - [Shape `SiteAskedDoc`](#shape-siteaskeddoc)
  - [Shape `SiteDoc`](#shape-sitedoc)
  - [Shape `SiteDownloadsDoc`](#shape-sitedownloadsdoc)
  - [Shape `SiteHealthDoc`](#shape-sitehealthdoc)
  - [Shape `SiteLogin`](#shape-sitelogin)
  - [Shape `SiteSecrets`](#shape-sitesecrets)
  - [Shape `SiteSettings`](#shape-sitesettings)
  - [Shape `SiteSettingsInput`](#shape-sitesettingsinput)
  - [Shape `SiteTallyDoc`](#shape-sitetallydoc)
  - [Shape `SourceAddRequest`](#shape-sourceaddrequest)
  - [Shape `SourceChoice`](#shape-sourcechoice)
  - [Shape `SourceDoc`](#shape-sourcedoc)
  - [Shape `SourceKindDoc`](#shape-sourcekinddoc)
  - [Shape `SourceSaveRequest`](#shape-sourcesaverequest)
  - [Shape `SourceSettingsDoc`](#shape-sourcesettingsdoc)
  - [Shape `SourceTestRequest`](#shape-sourcetestrequest)
  - [Shape `SourceType`](#shape-sourcetype)
  - [Shape `SpeechDoc`](#shape-speechdoc)
  - [Shape `SpokenDoc`](#shape-spokendoc)
  - [Shape `Standing`](#shape-standing)
  - [Shape `StatusDoc`](#shape-statusdoc)
  - [Shape `SubtitleVariant`](#shape-subtitlevariant)
  - [Shape `SyncMethod`](#shape-syncmethod)
  - [Shape `SyncRequest`](#shape-syncrequest)
  - [Shape `TagRule`](#shape-tagrule)
  - [Shape `TagRuleInput`](#shape-tagruleinput)
  - [Shape `TargetDoc`](#shape-targetdoc)
  - [Shape `TestDoc`](#shape-testdoc)
  - [Shape `TestReason`](#shape-testreason)
  - [Shape `TimingAction`](#shape-timingaction)
  - [Shape `TimingKind`](#shape-timingkind)
  - [Shape `TimingMethod`](#shape-timingmethod)
  - [Shape `TimingRequest`](#shape-timingrequest)
  - [Shape `TimingSettings`](#shape-timingsettings)
  - [Shape `TimingSettingsInput`](#shape-timingsettingsinput)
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
  - [Shape `TitleLanguagesRequest`](#shape-titlelanguagesrequest)
  - [Shape `TokenSecret`](#shape-tokensecret)
  - [Shape `TrackDoc`](#shape-trackdoc)
  - [Shape `TryResult`](#shape-tryresult)
  - [Shape `UnclearDoc`](#shape-uncleardoc)
  - [Shape `UnidentifiedDoc`](#shape-unidentifieddoc)
  - [Shape `UnidentifiedReason`](#shape-unidentifiedreason)
  - [Shape `Unread`](#shape-unread)
  - [Shape `UploadRequest`](#shape-uploadrequest)
  - [Shape `Upstream`](#shape-upstream)
  - [Shape `VersionAnswer`](#shape-versionanswer)
  - [Shape `View_BackupSettings`](#shape-view_backupsettings)
  - [Shape `View_CleanUpSettings`](#shape-view_cleanupsettings)
  - [Shape `View_EmbeddedSettings`](#shape-view_embeddedsettings)
  - [Shape `View_GeneralSettings`](#shape-view_generalsettings)
  - [Shape `View_LanguageSettings`](#shape-view_languagesettings)
  - [Shape `View_LogSettings`](#shape-view_logsettings)
  - [Shape `View_MetadataSettings`](#shape-view_metadatasettings)
  - [Shape `View_ReachSettings`](#shape-view_reachsettings)
  - [Shape `View_ScanSettings`](#shape-view_scansettings)
  - [Shape `View_SearchSettings`](#shape-view_searchsettings)
  - [Shape `View_SignInSettings`](#shape-view_signinsettings)
  - [Shape `View_SingleSignOnSettings`](#shape-view_singlesignonsettings)
  - [Shape `View_SiteSettings`](#shape-view_sitesettings)
  - [Shape `View_TimingSettings`](#shape-view_timingsettings)
  - [Shape `WaitDoc`](#shape-waitdoc)
  - [Shape `WaitingDoc`](#shape-waitingdoc)
  - [Shape `Wanted`](#shape-wanted)
  - [Shape `WantedBy`](#shape-wantedby)
  - [Shape `WantedInput`](#shape-wantedinput)
  - [Shape `WhyNot`](#shape-whynot)
  - [Shape `Withdraw`](#shape-withdraw)

## Overview

The calls for signing in, for people and for API keys begin with /api/auth. They are in docs/openapi.json, and on the page that subflux itself serves at /api/reference.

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

`outcome_unknown` (502) answers a write whose effect is not known\: it may have run. A client sends an operation whose `x-resend` is `key` or `tag` again by itself, as "Sending a write again" says; of any other, and when that time is over, the person reads the result before sending it again. A row's union holds it exactly when the row can answer it. On a `Keyed` row the binder answers it to a run whose outcome the store does not establish, and a resend under the key replays the record that run committed or runs once more; it is httpwire's own code, never kept from a handler. Any other write answers it through an `Owners` mapping that sends a store's unknown-commit error to it. A row that records an outside write's state answers a success naming that state, and `outcome_unknown` only when nobody knows whether that record was saved.

`action_unresolved` (409, `no_effect`) is a handler's refusal of a press while an earlier act on the same object has no settled outcome (app API layer guide 4.7); httpwire never answers it on its own. Its detail, `ActionUnresolved` in Go, carries `action_id`, the row that holds that act's state, and `since`, the time of the press it waits on. The code has no fixed delay\: an answer carries `retry_after_ms` and `Retry-After` when the handler sets `Error.RetryAfter` to the time left in the act's bound. An app's catalog set may give it other words but not another detail type. A `Keyed` row's handler that answers it keeps it, so a resend under the key replays it.

### The wire version

Every answer carries `Wire-Version`, the API's version as two numbers such as `3.4`, whatever a handler set. The first number grows when a client built for the version before can no longer rely on the API, and the second when something is added. So a client built for 3.4 works with 3.4 and every later 3 version, and neither with 3.3 nor with 4.0. A corrected text raises neither number. The row `document.version`, where the API serves it, answers the same number as JSON without a sign-in.

A write may name in `Wire-Version` the version its client was built for, and a `Keyed` write must. A version this API does not serve answers `wire_mismatch` (409), and so do a `Keyed` write naming none, a value that is no version, and two values that differ. Any other write naming none passes, whatever version the API has. The binder answers `wire_mismatch` before any handler, so it says that this request did nothing, and a client reads it with `no_effect` and `pre_lookup` whatever the document says. Any other answer to a write whose client this API does not serve is unknown to that client.

A `Keyed` write sent again gets its kept answer after an update of the server too, also from a version that no longer serves its client, and that answer carries the `Wire-Version` the request names. The version is part of what makes two requests the same, so a client built for 3.5 or 4.0 never gets an answer kept for one built for 3.4, which it may not be able to read. A `Keyed` write for a version this API does not serve is refused only once its key's lookup found no kept answer, so what the lookup itself refuses comes first. The refusal says nothing about an earlier request with the same key.

### Request ids

`X-Request-Id` goes both ways. An API answers with its context's id when that is valid, else the request's first `X-Request-Id` when that is valid, else a fresh one; a `Keyed` row's request always gets a fresh one, never the inbound one. A refusal written in front of the APIs, as `ListenerResponder` writes one, or by `Catalog.WriteError` outside an API reads no inbound header\: its id is the context's when valid, else the valid id the response already holds when it holds only one, else a fresh one. Every answer's `X-Request-Id` is this request's id, whatever a handler set, and a refusal's `request_id` is the same id, except that a replayed answer's body keeps the first request's.

### Accounts

`Account-Expect` is a request header\: one sf-string naming the account the request was built for, `""` signed out. A `Public` row ignores it. On any other row, a malformed one, two field lines, one naming another account than the principal's, `""` from a principal that is not signed out (an API key included), any value from a principal with no account hint, or none on a session's write, on a session's check of a WebSocket or on any write to a row that signs a principal in or out, answers `account_mismatch` (409); any other request naming none passes. A page can give a WebSocket no header, so a session names the account in its address, as `account_expect` with the account hint alone and no quotes; none, another one or two of them answer `account_mismatch` too. A row with `x-admitted-by` is checked by the adapter that member names. It holds a request that carries a session or an API key to the same rules, on a `Public` row too where it acts on that session, such as a sign-out. It asks for no account where nobody is known yet, such as at a sign-in.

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

A cursor is a [go/sealed](https://github.com/cplieger/go/tree/dev/core/sealed) value that expires in 24 hours\: its payload is a direction byte and a position of at most 1,024 bytes, so a cursor is at most `sealed.ExpiringLen(1 + 1,024)`, 1,416 bytes. Its purpose binds it to the row's name and the route the API registers it at (its method and full path, including any prefix the row is served under), the values of the row's path wildcards as routed, the query parameters other than the page's and `counts` as `url.ParseQuery` gives them, before they convert to the row's fields (a declared set sorted, its repeats dropped) and the request headers the row declares as received, on a row that is not `Public` the owner `WithCursorOwner` names for the principal, so only a principal it names the same owner for opens it, and the SHA-256 of the bind\: a value of the structure the handler walks, such as the generation of the table or index it pages, or nil, so a cursor opens only while the bind has the value it was sealed under. A cursor that does not open, being invalid, longer than 1,416 bytes, expired or sealed for other bindings, answers `cursor_invalid`, and the client drops the cursor and reads the list again from its first page\: the same cursor sent again is refused again while its cause holds. Cursors also stop opening after a key rotation, and at a restart when the server keeps no key ([`WithSealer`](https://pkg.go.dev/github.com/cplieger/go/httpwire#WithSealer)). A sealer that holds no key, such as the `Sealer` of a key file not yet created or already closed, answers a list read whose path, query and headers pass their checks `sealing_key_unavailable` (503) before its handler runs and before the cursor's length is checked. When the key is lost after that check, [`OpenCursor`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Call.OpenCursor) answers it to a read that sent a cursor. The client retries with the same cursor after the wait; the code is `no_effect` and `pre_lookup`, and every `List` row's union holds it. No other row holds it. A key lost once the cursor is open, or on a read that sent none, makes `SealNext` and `SealPrev` return an error. A handler that returns it answers `internal_error` unless the server maps that error. A handler that answers a success without opening the cursor its request sent, or a `cursor_invalid` or `sealing_key_unavailable` that `OpenCursor` did not issue, answers `internal_error`.

[`Seal`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Seal) and [`Open`](https://pkg.go.dev/github.com/cplieger/go/httpwire#Open) use the same sealer for a handle bound to one purpose and one credential, which opens until the ttl `Seal` was given.

### Searching, sorting and counting a list

Every list that can be searched, sorted or counted takes the same query parameters. Each operation names those that it has.

- **`q`** is what a person types, 1 to 256 bytes. Each word of it has to stand somewhere in the fields that `x-searches` names, as a part of a word too, in any order. Case, accents and apostrophes make no difference\: `pokemon` finds "Pokémon", and `oceans` finds "Ocean's". What stands in double quotes is one piece\: `"no restarts" january`. An operation without `x-searches` says in its description how it finds.
- **`sort`** is the name of an order. It goes up, and with `-` in front of it down\: `title` is A to Z, `-updated` is the newest first. Without it a list has the first order that the parameter lists. `match` has the best hits of `q` first. A list that has it takes it on its own while there is a `q`, and without one it is the first other order.
- **A filter** that takes several values has its name repeated\: `state=open&state=merged` finds both. Yes and no are `true` and `false`, and a filter that is left out filters nothing.
- **From and to** end in `_from` and `_to`, and both include the value they name\: `updated_from=2026-12-28T00:00:00Z`.
- **`counts=true`** asks for the numbers behind the filters. `counts.state.open` is how many rows there would be with `state=open` in place of the filter `state` that was sent, while everything else stays. Of a filter with more than 100 values the most frequent are counted, and `counts_more` names it. The numbers of one filter need not add up to `total`, since a row can have several values. A client that wants the numbers alone sends `limit=1`.

A cursor belongs to its `q`, `sort` and filters. With others it answers `cursor_invalid`, so a client that changes one of them reads from the first page. `counts` can differ between two pages.

### Idempotency keys

A `Keyed` row requires one `Idempotency-Key` field line holding one quoted string of 22 to 255 base64url characters ([RFC 4648](https://www.rfc-editor.org/rfc/rfc4648) section 5; a UUID passes), with any spaces or tabs around it. The server checks the key's spelling and length alone. It checks the key after the path's empty and dot-segment values, the media type, the body's size and JSON form and `If-Match`, so a request one of those refuses gets that refusal first, or `wire_mismatch` when this API does not serve the version it names, and before any lookup. The path, query, headers and body are read into the row's types only once the lookup lets the request run. A missing key answers `idempotency_key_required`. A key outside that grammar, or more than one `Idempotency-Key` field line, answers `idempotency_key_invalid`. Any other row refuses the header with `idempotency_key_unsupported`, but for a row with `x-admitted-by`, which gives a resend no protection and may ignore the header. A key is held per row and key, and its record carries a digest of the admitting principal's kind and credential, which every lookup compares, so one principal never replays another's answer.

A resend with the same key is looked up as any request is. Under another credential than the record's it gets `idempotency_credential_changed`. Under the same credential, the same request gets the kept answer with the `Wire-Version` it names and its own `X-Request-Id`, and another request gets `idempotency_key_reused`. Two requests are the same when their path values, `Wire-Version`, declared headers as sent, the headers the guard reads for the row, `If-Match` tag and JSON body's bytes are, and, on a row that declares a query, their query parameters as parsed. A body spelled another way (member order, whitespace, `1` or `1.0e0`) or an optional member sent as its zero value makes another request, so a resend sends the bytes it sent first. The parsed query ignores the order of its names and how a value is percent-escaped, keeps the order of one name's values, and sorts a list the row declares as a set with its repeats dropped. A query that does not parse compares as its raw bytes. A row that declares no query ignores the query. A refusal of the first run is its answer too, so after it a new try takes a new key. Only a refusal with `no_effect` that says in `retry_after_ms` when to come back is not kept\: the same key runs again.

A request that reaches the key's claim while another on its row and key is looked up or run gets `idempotency_in_flight` (409) at once and runs nothing. Its `retry_after_ms` is always present\: the time left of the first request's run budget, at least 1 ms. A request past either cap on keyed requests in flight, 1,000 per credential and 10,000 overall, answers `idempotency_store_full` before the claim, a resend included.

A run's budget is the server's `WriteTimeout`, else 2 minutes. A kept answer replays until the key's lookup time, rounded up to a whole millisecond, plus the run's budget and the row's window, cut to whole milliseconds; the operation's `x-idempotency` gives the window as `window_s` in whole seconds, rounded down. A run whose outcome the server cannot establish answers `outcome_unknown`, as the error envelope describes. A resend under the key is then looked up as any request is\: a live record answers by the rules above, and an empty slot runs the request once more, unless this API no longer serves the version it names (`wire_mismatch`).

### Tags and If-Match

An `IfMatch` row takes one `If-Match` header holding one quoted tag\: missing is `if_match_required` (428), malformed `if_match_invalid`, another tag `stale_version` (412).

Every write that lands gives a new tag, also a write that changes nothing, and no two states ever have one tag\: not after a value was changed back, not when a new thing takes the name of a removed one, and not after an older file is restored. Tags drawn at random do that by themselves. A counter in the file gives its numbers out a second time after a restore, so its tags carry a random part that each start of the app draws anew for the tags it gives. A restart leaves the tags that are there as they are.

A tag is the store's own text, opaque to httpwire\: any run of visible ASCII other than `"` (an RFC 9110 section 8.8.3 strong entity-tag's characters, obs-text left out), sent inside `If-Match`'s quotes and answered in a read's `tag` field. httpwire hands an `IfMatch` row's handler the text inside the quotes, and the handler answers `stale_version` unless it equals the store's current tag byte for byte. A write that a client sends again after a lost answer names the tag of its first sending. The handler knows it by `httpwire.Attempt`, runs nothing, and answers a success with the tag that the thing has now.

### Sending a write again

A connection can break after the server ran a write and before its answer arrives, so the client does not know whether the write happened. `x-resend` on each operation that writes says in `by` how a client sends the write again on its own\:

- `key`\: the operation takes an `Idempotency-Key`. The client sends the request again with the same key until half of the window in `x-idempotency` has passed.
- `tag`\: the operation is a `PUT` or a `DELETE` under `If-Match` that takes JSON or no body and asks for a sign-in or a key. The client sends the request again with the same tag for up to 2 minutes.
- `never`\: the client does not send the write again on its own.

The time counts from the first sending. Every sending is the same request\: the same path, query, `Wire-Version` and headers of the operation, the same bytes of the body, and the same key or tag. It comes from the same sign-in or API key, whose cookie or secret may have been renewed in between. The client waits 1 second before the second sending and doubles the wait each time. Where an answer gives a longer `retry_after_ms`, it waits that long. It looks at the time right before each sending, and a wait that would last longer than the time that is left ends the write. A computer that slept can have two clocks that disagree, so the client goes by the one that says more time has passed.

The server runs such a write at most once. A repeat gets a success as the first sending did\: under a key the kept answer, under a tag one with the tag that the thing has now. A `DELETE` that is sent again under its tag gets the code in `gone`. The server knows a repeat under a tag only while no later write changed the thing\: after one, it answers `stale_version`.

What came back says what the client does next with a write of `key` or `tag`\:

- No answer within the client's own limit, such as 30 seconds, an answer that breaks off, a 502, 503 or 504 that is no error envelope, or `outcome_unknown`\: it sends the write again.
- `idempotency_in_flight`, `store_unavailable`, or a 429 or 503 whose code has both `no_effect` and `pre_lookup`\: it sends the write again. These are about the server at this moment. A refusal of the app's own, such as a full queue, is an answer and ends the write.
- A success that the operation declares\: the write is done.
- The code that `x-resend` names in `gone`, on a `DELETE` that was sent before\: the thing is not there, so the write is done. On the first sending it is a refusal as any other.
- Any other refusal ends the write, and the client shows what it names. `action_unresolved` is one\: it names an act that is still going on.
- Anything else ends the write too, such as a redirect or a web page that a proxy sent. The client follows no redirect.

A write that ended without a success, or whose time is over, did nothing only if every sending got a refusal with `no_effect` other than `idempotency_in_flight`. The client then shows the last one. In every other case the write may have run\: the client says so, and reads what is there now. The same holds for a write of `never` after its one sending.

### Conditional reads

A `Conditional` row is a GET whose 200 carries an `ETag`, a required header of its 200 in the document. A request whose `If-None-Match` matches the current entity-tag is answered `304 Not Modified` with no body ([RFC 9110](https://www.rfc-editor.org/rfc/rfc9110) sections 13.1.2 and 15.4.5). The match is the weak comparison over every field line, and `*` matches only as the whole field. A 304 carries the `ETag`, `Cache-Control`, `Vary` and `Expires` its 200 would carry.

### Streams and live lists

A `Stream` row answers `text/event-stream`, the [server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html) format. Its operation's 200 lists each event it sends under `x-events`, with the event's name and the schema of its `data`, one JSON value. httpwire does not write or check an event\: the server's publisher keeps each event's `data` within its schema's bounds and writes its sets sorted by wire text, repeats dropped.

A page learns that a list changed by the list's version. Every 2xx, 404 and 410 of a read that names lists (`x-changes`) carries `List-Version`, an [RFC 9651](https://www.rfc-editor.org/rfc/rfc9651) dictionary with the version of each, such as `tasks="7KQ2M9XW4RTB.41"`, taken before the rows were read. `lists.live` says at which version each list the client asks for is\: when the stream opens, after each change, and at least every 15 seconds. `lists.now` answers the same once. A client compares the two versions, and reads the list again when they differ. The part of a version before the first dot names the run of the server. When a read has another one than the last word of the stream, that stream leads to a server that is gone, and the client opens a new one. A version says nothing else, and the higher of two is not the newer one. A list missing from what they say may not be read by the caller.

### Caching, waits and HTTP versions

Every answer carries `Cache-Control: no-store`, refusals, replays and bodiless answers included, whatever a handler set; a stream its producer writes carries `Cache-Control: no-store, no-transform`, so no compliant proxy transforms its events; one may still buffer them.

A refusal that carries a wait carries `Retry-After` in whole seconds, rounded up; the envelope's `retry_after_ms` gives the wait in milliseconds, rounded up. Every 429 has one. A `Retry-After` set in front of the server's writer, such as by a listener-wide rate limiter, can come with no `retry_after_ms`. The server's guide, [Answers and errors](https://github.com/cplieger/go/blob/dev/httpwire/docs/binder.md#answers-and-errors), says when a refusal carries a wait.

A row may also take request headers of its own, each an `in: header` parameter of its operation. A header name matches in any case. Each takes one value, and a required one missing, one sent twice, or a value outside its schema answers `bad_header` (400) with no `fields`, since a header name is never a field path. A header the server's sign-in check reads is an `in: header` parameter too, and that check refuses it with a code of its own in the operation's `x-error-codes`. Where only some callers send it, `x-principal-kinds` names them\: a sign-in session, an API key, or both. No row takes `Wire-Version`, `Wire-Passive`, `Account-Expect`, `X-Request-Id`, `Idempotency-Key`, `If-Match`, `If-None-Match`, a credential, body framing or connection header, or `Client-Version` as its own.

A client sends `Wire-Passive: ?1` on a read it starts on its own, such as reading a list again because it changed, so the server counts the read as a poll, not as the person's activity. The first read when a view opens and a read the person asks for carry none. Only `?1` marks a read passive; the app's guard decides what counts as activity. Every row accepts it, and it changes nothing in the answer.

A `Raw` row answers over HTTP/1.1 or HTTP/2 only\: an HTTP/1.0 request to one answers `http11_required` (426, `no_effect` and `pre_lookup`) with `Upgrade: HTTP/1.1` and `Connection: Upgrade, close`, since HTTP/1.0 reads a closed connection as the answer's end and a cut download would read as whole. Every other row serves HTTP/1.0.

### How the TypeScript client reads an answer

`clientRequest` answers by the first of these rules that applies, and a failure is returned, never thrown.

#### Rule 1

`invalid`, with nothing sent\: an `undefined` spec; a spec whose method and path, as URL parsing resolves it with its dot segments, do not match its `route` (a HEAD matches its GET row's route, each `{name}` one non-empty segment, the path on the page's origin without userinfo); an `answers` status outside 2xx, `ifNoneMatch` on a method other than GET, a header `Headers` refuses, one named twice in any case, or one the transport sets; `replay` on a GET or HEAD, beside `setsAccount` or `ifNoneMatch`, or with a bytes body or answer; a `wire` that is not 16 lowercase hex digits; and an `opts.expect` that is no sf-string.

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

## Area `backups`

The backups of the app\: each night's, those by hand and by a key, and the way back to one. No call hands out a file.

### `GET /api/backups/attempts/{attempt}` backups.attempts.get

Read how an attempt went

Answers whether the backup is made, or its settings are back. The app knows the last twenty attempts until it ends. After that the list of the backups says what was made, and the history of the settings what was changed.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

Parameters of backups.attempts.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `attempt` | path | yes | string | `1` to `255` bytes | |

Answers of backups.attempts.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`BackupAttempt`](#shape-backupattempt) |

Errors of backups.attempts.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/back` backups.back

Go back to an earlier state

Replaces all data of the app with that of an earlier state, as bringing a backup back does.

Access\: a signed-in session with scope `users`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`BackupBack`](#shape-backupback)

Parameters of backups.back

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.back

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`BackupAsked`](#shape-backupasked) |

Errors of backups.back

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_not_agreed`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`backup_folder_gone`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/backups/folders` backups.folders

Read the folders to choose from

Answers the folders that can hold the backups, by name, whether each lies on the disk of the data, and which one is chosen.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

Answers of backups.folders

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`BackupFolders`](#shape-backupfolders) |

Errors of backups.folders

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/make` backups.make

Make a backup now

Begins a backup and answers the name of the attempt. Read that attempt until it has ended. An API key makes one in five minutes.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of backups.make

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.make

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`BackupAttempt`](#shape-backupattempt) |

Errors of backups.make

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`backup_recent`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/move` backups.move

Choose the folder for the backups

Sends the backups to another folder from now on. Those that are there already stay where they are.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`BackupMove`](#shape-backupmove)

Parameters of backups.move

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.move

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of backups.move

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_folder_closed`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/backups/replaced` backups.replaced

Read the earlier states of the app

Answers what an update, a restore or a reset has replaced, until when it is kept, and whether this version can go back to it.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

Answers of backups.replaced

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`BackupReplaced`](#shape-backupreplaced) |

Errors of backups.replaced

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/restore` backups.restore

Bring a backup back

Replaces all data of the app with that of the backup. The app starts again for it. What was there before stays among the earlier states. The state of the backups says how it went, under the time that this call answers.

Access\: a signed-in session with scope `users`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`BackupRestore`](#shape-backuprestore)

Parameters of backups.restore

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.restore

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`BackupAsked`](#shape-backupasked) |

Errors of backups.restore

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_folder_gone`](#errors), [`backup_running`](#errors), [`backup_not_agreed`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/backups/runs` backups.runs

Read which backups there are

Answers each backup with when, why and by whom it was made, how much is in it, what is not, and whether this version can take it back. The newest is first.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

Answers of backups.runs

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`BackupRuns`](#shape-backupruns) |

Errors of backups.runs

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_folder_gone`](#errors), [`backup_running`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `DELETE /api/backups/runs/{run}` backups.runs.delete

Delete a backup

Deletes a backup with all its files, for good.

Access\: a signed-in session with scope `users`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of backups.runs.delete

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `run` | path | yes | string | `1` to `255` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.runs.delete

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of backups.runs.delete

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/settings` backups.settings

Bring back the settings of a backup alone

Begins to bring back the settings of a backup and answers the name of the attempt. Read that attempt until it has ended. The data of today stays, and the app goes on running. What belongs to this installation, such as its address, stays, and the values of the backup are offered. A backup has no secrets, so the attempt names those that a person has to type. It asks for the rights that bringing in a file of settings asks for.

Access\: a signed-in session with scope `users`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`SettingsOf`](#shape-settingsof)

Parameters of backups.settings

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.settings

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`BackupAttempt`](#shape-backupattempt) |

Errors of backups.settings

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_not_agreed`](#errors), [`backup_newer`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`backup_older`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/backups/state` backups.state

Read how the backups stand

Answers when the last good one was made, whether one is being made, what is wrong, how many of each thing there are now, in which time zone the hour of the nightly one is, and how the last way back went.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `backupapi`

Answers of backups.state

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`BackupState`](#shape-backupstate) |

Errors of backups.state

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/backups/withdraw` backups.withdraw

Take back what waits for the restart

Takes back a wish for a backup or an earlier state that waits because the app has not started again. It names the one it means, and is refused when that one does not wait any more.

Access\: a signed-in session with scope `users`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `backupapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Withdraw`](#shape-withdraw)

Parameters of backups.withdraw

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of backups.withdraw

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of backups.withdraw

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_body`](#errors), [`invalid_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`backup_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`backup_running`](#errors), [`backup_folder_gone`](#errors), [`backup_newer`](#errors), [`backup_older`](#errors), [`backup_damaged`](#errors), [`backup_other_app`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `candidates`

Subtitles a manual search found, downloaded by handle.

### `POST /api/candidates/download` candidates.download

Download a candidate

Starts a download job for a handle from instances.candidates; a handle starts one download. What you pick is saved also when the timing check calls it another cut of the video; its verdict is then different\_cut. It stays until you say otherwise\: its language and variant are locked. With keep\_looking it counts as found by subflux itself\: it takes the place of the automatic file, has to pass the checks of a scan, and is replaced once a better one is there. That is for a candidate with automatic true whose language is not locked. A resend with the same Idempotency-Key and body answers the same job.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`site_off`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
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

## Area `ended_jobs`

The background jobs that have ended, and how.

### `GET /api/ended-jobs` ended\_jobs.list

List ended jobs

The jobs that have ended, the last one first\: each with its cause where it failed. kind, once or more often, source and outcome narrow the list, so kind=scan with a source are the last scans of that source. A job is kept for 30 days, and at most the last 1,000 of each person and of subflux itself, and 10,000 of all people together.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of ended\_jobs.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | no | array of [`JobKind`](#shape-jobkind) | `0` to `16` items; one name=value per element | |
| `source` | query | no | string | | |
| `outcome` | query | no | [`JobOutcome`](#shape-joboutcome) | | |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of ended\_jobs.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_JobDoc`](#shape-list_jobdoc) |

Errors of ended\_jobs.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `files`

Subtitle files beside a video\: upload, timing, sync and deletion.

### `POST /api/instances/{instance}/files/{name}/choose` files.choose

Say which file is subflux's own

When somebody renames a subtitle that subflux wrote and copies it too, subflux cannot tell which file is its own. It then looks after none of them\: library.item.get lists the subtitle in unclear, under its last name, with the files that hold its text in could\_be. This call says which one it is, with that last name in the path and its version as If-Match\: file names one of could\_be, which subflux keeps in time and replaces by a better one from then on. none says that all of them are yours, and subflux leaves them alone. No file changes. One that is not in unclear any more answers 404 file\_missing.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`ChooseFileRequest`](#shape-choosefilerequest)

Parameters of files.choose

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.choose

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of files.choose

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`timing_invalid`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `GET /api/instances/{instance}/files/{name}/content` files.content

A subtitle file itself

The file byte for byte as it lies beside the video, to be saved under its name. files.render has the same subtitle in a form that a video in a browser can show.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of files.content

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |

Answers of files.content

| Status | Answer |
| --- | --- |
| 200 OK | bytes of `application/octet-stream` |

Errors of files.content

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/files/{name}/correct-name` files.correct\_name

Correct a file's name

Some programs write a language in a way that a media server reads as another one or as none, such as pob for Brazilian Portuguese. This gives the file the name in its better\_name, such as Movie.pt-BR.srt for Movie.pob.srt, and changes nothing in it. It never replaces another file\: 409 name\_taken, or rename\_unsafe on a share that cannot promise that. A file without a better\_name answers 409 name\_fine. The program that wrote the file may not find it under the new name and fetch it again.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of files.correct\_name

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.correct\_name

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`FileDoc`](#shape-filedoc) |

Errors of files.correct\_name

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `DELETE /api/instances/{instance}/files/{name}` files.delete

Delete a subtitle file

Removes the file while the version sent as If-Match still names it, else 412 stale\_version. A VobSub .sub is listed but never deleted (422 format\_unsupported), since its .idx would be orphaned. A retry after a lost success answers 404 file\_missing.

Access\: an API key with scope `delete_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `delete_subtitles` or `key` (HTTP bearer) with scope `delete_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag, and `file_missing` then means done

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
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/files/delete-many` files.delete\_many

Delete up to 500 subtitle files

Deletes each listed file whose tag is still the version its caller saw, and says of each in its order what happened\: no error for a deleted one, else the code and the message files.delete refuses it with, such as stale\_version or file\_missing, or internal\_error when something went wrong that the log names. One that is refused stops no other.

Access\: an API key with scope `delete_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `delete_subtitles` or `key` (HTTP bearer) with scope `delete_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`DeleteFilesRequest`](#shape-deletefilesrequest)

Parameters of files.delete\_many

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.delete\_many

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`DeletedFilesDoc`](#shape-deletedfilesdoc) |

Errors of files.delete\_many

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`timing_invalid`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `GET /api/instances/{instance}/files/{name}` files.get

One subtitle file

A file beside a video as library.item.get lists it, with the version a change of it sends as If-Match.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/files/{name}/never-again` files.never\_again

Delete a file for good

Deletes a subtitle that subflux fetched from a site, as files.delete does, and has no search take it again for the episodes or the movie in this video. subflux looks for another one at once. The bar stays when the video is replaced. A person can still pick the subtitle from the candidates, where why\_not says never\_again. library.item.get lists the bars in never\_again, and library.take\_again takes one back.

Access\: an API key with scope `delete_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `delete_subtitles` or `key` (HTTP bearer) with scope `delete_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of files.never\_again

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `name` | path | yes | string | `1` to `255` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of files.never\_again

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of files.never\_again

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`file_missing`](#errors), [`not_found`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/files/{name}/render` files.render

Preview a timing as WebVTT

The file's cues under a proposed timing, as WebVTT for the 10-minute preview window starting at from\_ms, shifted so the window starts at 0; send the from\_ms of the instances.preview stream it overlays. Writes nothing. A POST because a piecewise timing does not fit a URL. The body is at most 256 KiB.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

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
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/files/resync` files.resync

Sync up to 500 files

Starts one job that syncs each listed file and writes only verified results. A file that changed since is left alone. After a restart of subflux, or once a media folder that was away is back, a new job goes on with the files left\: the first one ends interrupted, and the new one has its id as scope. More than 500 files is invalid\_body with field code range at items. The body is at most 1 MiB, which holds 500 files with 255-byte names however the client escapes them.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 400 Bad Request | [`invalid_body`](#errors), [`preview_range`](#errors), [`timing_invalid`](#errors), [`bad_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`job_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`sound_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/instances/{instance}/files/{name}/sync` files.sync

Propose a sync

Starts, or returns, a sync job that tries to find a timing for the file and leaves the subtitle file untouched; jobs.proposal reads the result it retains.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 409 Conflict | [`job_not_cancellable`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`file_unreadable`](#errors), [`sound_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/instances/{instance}/files/{name}/timing` files.timing.save

Save a file's timing

Moves the cues of one subtitle file as you say, sending the file's version as If-Match. The original cues are kept, so a later timing starts from them and identity brings them back. A file subflux did not download becomes one it manages. The body is at most 256 KiB.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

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
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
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

Starts a download job that delivers a subtitle file or archive you send for one item, target and variant, through the archive caps, parsing and the timing match, numbered and pinned, labelled Uploaded by you. It is saved also when the timing check calls it another cut of the video; its verdict is then different\_cut. bytes is the file in base64, at most 10,000,000 bytes decoded; the body is at most 13,398,872 bytes. A resend with the same Idempotency-Key and body answers the same job.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`site_off`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `history`

The record of subtitle deliveries and refusals.

### `GET /api/history/days` history.days

Download history by day

How many subtitles were added where there was none, replaced by a better one, refused, or had their time corrected, on each of the last days and from each site. The conditions are those of history.list. days is 30 without it. A day begins at midnight in subflux's own time zone, and today is the last one.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Search\: [`q`](#searching-sorting-and-counting-a-list) finds words in `title`, `alt_titles`, `release`

Parameters of history.days

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | query | no | string | | |
| `item` | query | no | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |
| `kind` | query | no | [`MediaKind`](#shape-mediakind) | | |
| `target` | query | no | string | | |
| `result` | query | no | array of [`TryResult`](#shape-tryresult) | `0` to `5` items; one name=value per element | |
| `q` | query | no | string | `1` to `256` bytes | |
| `site` | query | no | string | `1` to `32` bytes | |
| `round` | query | no | integer | `0` to `9007199254740991` | |
| `days` | query | no | integer | `0` to `92` | |

Answers of history.days

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`HistoryDaysDoc`](#shape-historydaysdoc) |

Errors of history.days

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `POST /api/history/{try}/fetch-again` history.fetch\_again

Fetch a subtitle of the history again

Starts a download job for the subtitle that this line of the history brought, also when a better one has taken its place since\: a line that replaced one names it in replaced\_id. Its site sends it once more, which costs one of the downloads it gives in a day, unless subflux still has the file from a moment ago. It is saved as a pick of yours that stays, beside the one that is there, and timed anew. When the site has it no more, the job fails and nothing changes.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

Parameters of history.fetch\_again

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `try` | path | yes | integer | `0` to `9007199254740991` | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of history.fetch\_again

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of history.fetch\_again

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`site_off`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/history` history.list

Download history

Delivery and refusal attempts, newest first, for the whole library, one root or one item, one page per call. Every further condition narrows the list\: kind is episode or movie; target is a language, site a subtitle site; round one of rounds.list; result, once or more often, is delivered, refused or retimed, or of what was delivered added where there was none or replaced; season is one season, best with root. total counts what the conditions leave. An item of another root than the one named has no rows, and a title that no source lists any more is found by its release alone.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Search\: [`q`](#searching-sorting-and-counting-a-list) finds words in `title`, `alt_titles`, `release`

Parameters of history.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | query | no | string | | |
| `item` | query | no | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |
| `kind` | query | no | [`MediaKind`](#shape-mediakind) | | |
| `target` | query | no | string | | |
| `result` | query | no | array of [`TryResult`](#shape-tryresult) | `0` to `5` items; one name=value per element | |
| `q` | query | no | string | `1` to `256` bytes | |
| `site` | query | no | string | `1` to `32` bytes | |
| `round` | query | no | integer | `0` to `9007199254740991` | |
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
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `instances`

One video file\: its searches, candidates, preview, manual locks and notices to the media servers.

### `POST /api/instances/{instance}/candidates` instances.candidates

Manual search for one target

Asks the subtitle sites for one target and answers up to 50 ranked candidates, each with a handle that candidates.download takes within 15 minutes. A POST because it counts against the daily limits of the sites.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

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
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`site_off`](#errors), [`job_not_cancellable`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors) |

### `GET /api/instances/{instance}/labels` instances.labels

How the media servers label a video's subtitles

Asks every configured media server which subtitles it lists beside this video and under which names. A server has 5 seconds, and one that fails answers its error beside the others' labels.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| 404 Not Found | [`instance_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

### `POST /api/instances/{instance}/notify` instances.notify

Tell the media servers again

Tells each media server and the source of this video once more that its subtitles changed, as every write does\: for a server that still shows the old ones, that failed for this video too often, or that was down when subflux restarted. It answers before they are asked. A server that does not answer is asked again until it is back, unless subflux restarts before; media\_servers.list and sources.list say what is wrong with one.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of instances.notify

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of instances.notify

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of instances.notify

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`instance_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/instances/{instance}/preview` instances.preview

Video preview

Ten minutes of the video as fragmented MP4 from from\_ms, its timestamps starting at 0; ask again with a later from\_ms for what follows. For the timing editor\: send the same from\_ms to files.render. Each user streams one preview at a time\: opening another ends the previous one. A stream not read for 30 s ends\: reopen it at the playback position.

Access\: an API key with scope `watch`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `watch` or `key` (HTTP bearer) with scope `watch`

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
| 409 Conflict | [`preview_replaced`](#errors), [`job_not_cancellable`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`video_unreadable`](#errors), [`sound_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/instances/{instance}/search` instances.search

Search this video's missing subtitles now

Starts a search job for every configured target this video lacks.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 404 Not Found | [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`site_off`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/instances/{instance}/locks/{target}/{variant}/set-lock` instances.set\_lock

Lock or unlock a target

Sets the manual lock on one target and variant of every item of a video file at once; a locked target is never searched or replaced. Setting the same value twice changes nothing.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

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
| 404 Not Found | [`instance_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors) |

### `GET /api/instances/{instance}/speech` instances.speech

When somebody speaks

Listens to a piece of the video's first audio track, two minutes at most, and answers each stretch in which somebody speaks. For the timing editor, which draws it beside the lines of files.render. It takes some seconds for a large film on a slow disk, and nothing of it is kept.

Access\: an API key with scope `watch`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `watch` or `key` (HTTP bearer) with scope `watch`

Parameters of instances.speech

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `instance` | path | yes | string | | |
| `from_ms` | query | no | integer | `0` to `86400000` | |
| `length_ms` | query | no | integer | `0` to `120000` | |

Answers of instances.speech

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SpeechDoc`](#shape-speechdoc) |

Errors of instances.speech

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`preview_range`](#errors), [`timing_invalid`](#errors), [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`instance_unknown`](#errors), [`job_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`sound_unreadable`](#errors), [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`sync_capacity`](#errors), [`preview_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`job_unrecorded`](#errors), [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

## Area `jobs`

Background jobs\: their progress, results and cancellation.

### `POST /api/jobs/{id}/apply-proposal` jobs.apply\_proposal

Take a sync job's proposal

Writes the timing jobs.proposal shows into its file, for the job's starter, sending the version it shows as If-Match, while the file and its video are the ones the job looked at, else 412 stale\_version. A retry after a lost success answers 412 too\: reload the item.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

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
| 409 Conflict | [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `POST /api/jobs/{id}/cancel` jobs.cancel

Cancel a job

Asks a running job to stop; its starter or an admin may. Answers 200 with the job; status.get reports when it is Done.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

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

### `GET /api/jobs/{id}/files` jobs.files

The files of a sync of many

What a files.resync job did with each of its files, in their order, while it runs and for as long as its record is kept, though a backup does not have it\: synced with the offset it moved the subtitle by, unverified with the offset it did not trust, stopped, waiting, continued when a new job has gone on with it, or the code of what went wrong. Any other job has no files.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of jobs.files

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `id` | path | yes | string | | |

Answers of jobs.files

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`JobFilesDoc`](#shape-jobfilesdoc) |

Errors of jobs.files

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`job_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`job_not_cancellable`](#errors), [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`job_unrecorded`](#errors) |

### `GET /api/jobs/{id}` jobs.get

One job

A job's state, progress and outcome, live or from its record, kept as ended\_jobs.list says.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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

Every unfinished job, or those of each kind named, newest started first, a page at a time, at the published boot id and seq; status.get's unfinished counts them. A job that ends between pages drops out without shifting the rest; when nothing is left after a cursor, it answers the last page again.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of jobs.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | no | array of [`JobKind`](#shape-jobkind) | `0` to `16` items; one name=value per element | |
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

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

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

The targets with their variants and English names, and the close-variety switch.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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

### `GET /api/library/roots/{root}/files` library.files

List a root's subtitle files

The subtitle files beside each video of one root, or of one season of it, and the tracks inside it, as library.item.get lists them, one page of videos per call. It reads the folders, so a page takes longer than one of library.items. When the files of a video cannot be read, unread says why and the rest is answered.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of library.files

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of library.files

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_ItemFilesDoc`](#shape-list_itemfilesdoc) |

Errors of library.files

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`timing_invalid`](#errors), [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |

### `GET /api/library/items/{key}` library.item.get

One item with its files

The root, the item, its languages, every subtitle file with provenance, timing, lock and If-Match version, and the embedded tracks. An item in several files answers one of them, the first unless instance names another, and lists them all. Before there is a source that can be read, the files and tracks are null. When the files cannot be read, unread says why and the rest is answered. waits names each site that had nothing the last time and from when on a search by itself asks it again; a search by hand asks it at any time.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| 404 Not Found | [`item_unknown`](#errors), [`instance_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors), [`invalid_path`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`name_taken`](#errors), [`name_fine`](#errors), [`rename_unsafe`](#errors), [`video_gone`](#errors), [`media_denied`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`outside_root`](#errors), [`format_unsupported`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`write_pending`](#errors), [`media_root_unavailable`](#errors), [`order_unavailable`](#errors) |

### `GET /api/library/roots/{root}/items` library.items

List a root's items

The episodes or the movie of one root, or of one season of it, with coverage per configured target, one page per call.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of library.items

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |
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
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

### `GET /api/library/roots/{root}/lacking` library.lacking

Count the videos a search would ask for

How many videos of this root, or of one season of it, lack a subtitle that no person has locked\: those that library.search searches.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of library.lacking

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |

Answers of library.lacking

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`LackingDoc`](#shape-lackingdoc) |

Errors of library.lacking

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/library/roots/{root}/poster` library.poster

A root's poster

The picture its media source has of a series or movie\: the upright one, or with wide the one for a background. subflux keeps a copy and looks for a newer one after a week. An unchanged picture is not sent again to who sends the ETag of the last answer as If-None-Match.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of library.poster

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `wide` | query | no | boolean | | |
| `If-None-Match` | header | no | string | pattern `"^[\\x20-\\x7E]*$"` | |

Answers of library.poster

| Status | Answer |
| --- | --- |
| 200 OK | bytes of `image/gif` or bytes of `image/jpeg` or bytes of `image/png` or bytes of `image/webp`; header `ETag` |
| 304 Not Modified | no body |

Errors of library.poster

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`image_not_found`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`image_unavailable`](#errors) |

### `POST /api/library/roots/{root}/rescan` library.rescan

Refetch this root from its source

Starts a scan job for this root. What its videos lack is searched after that, as for a download the source has just told of. A root with one owning source needs no source parameter; one owned by several needs source, else 409 source\_ambiguous lists them in its detail.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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
| 404 Not Found | [`root_unknown`](#errors), [`source_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`source_ambiguous`](#errors), [`not_lockable`](#errors), [`not_fetched`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`scan_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`source_reloading`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/library/roots/{root}/reset-languages` library.reset\_languages

Give a title back to the rules

The rules in settings.languages decide again which subtitle languages the title wants. The subtitles that are there stay.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of library.reset\_languages

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of library.reset\_languages

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of library.reset\_languages

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/library/roots/{root}` library.root.get

One library root

A series or movie by key, as library.roots lists it.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/library/roots` library.roots

Find library roots

Series and movies by title, one page per call. Every condition narrows the list\: kind is episode or movie; status is missing, substitute or locked, in target when that is given, else in any wanted language. sort=missing is by how many subtitles a title lacks, so sort=-missing lists those that lack most first. sort=first\_shown is by the day a series was first shown or a movie came out in cinemas, online or on disc, and by the year where the source knows no day, so sort=-first\_shown lists the newest first. A title whose place in that order changes between two pages can be left out or come twice. With counts=true, missing\_subtitles is how many subtitles lack in all the titles these conditions leave.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Search\: [`q`](#searching-sorting-and-counting-a-list) finds words in `title`, `alt_titles`

Parameters of library.roots

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | no | [`MediaKind`](#shape-mediakind) | | |
| `status` | query | no | [`Standing`](#shape-standing) | | |
| `target` | query | no | string | | |
| `q` | query | no | string | `1` to `256` bytes | |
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
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

### `POST /api/library/roots/{root}/search` library.search

Search a season's or a title's missing subtitles now

Starts one job that searches every video of this root, or of one season of it, that lacks a subtitle, one after the other. It goes on without a page, jobs.cancel stops it, and done and total say how far it is. library.lacking counts the videos before. A site may have a daily limit, which a long series can use up. When nothing is missing, the job ends at once.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

Parameters of library.search

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `season` | query | no | integer | `0` to `9007199254740991` | |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of library.search

| Status | Answer |
| --- | --- |
| 202 Accepted | JSON [`JobDoc`](#shape-jobdoc) |

Errors of library.search

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`candidate_unknown`](#errors), [`instance_unknown`](#errors), [`try_unknown`](#errors), [`job_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`site_off`](#errors), [`job_not_cancellable`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 422 Unprocessable Entity | [`variant_unserved`](#errors), [`not_automatic`](#errors), [`target_unconfigured`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`search_capacity`](#errors), [`job_capacity`](#errors), [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`not_configured`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`order_unavailable`](#errors), [`job_unrecorded`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/library/roots/{root}/set-languages` library.set\_languages

Give a title its own languages

The series or movie wants these subtitle languages alone, whatever the rules in settings.languages say of it, and an empty list wants none. Its videos are searched for them at once. The choice stays with the title when its number changes, and while no source lists it. own\_languages of the title shows it.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`TitleLanguagesRequest`](#shape-titlelanguagesrequest)

Parameters of library.set\_languages

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `root` | path | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of library.set\_languages

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`RootDoc`](#shape-rootdoc) |

Errors of library.set\_languages

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`root_unknown`](#errors), [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `POST /api/library/items/{key}/never-again/{id}/take-again` library.take\_again

Let a search take a subtitle again

Takes back one bar of files.never\_again. The id is that of an entry of never\_again in library.item.get. The item is searched at once.

Access\: an API key with scope `get_subtitles`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `get_subtitles` or `key` (HTTP bearer) with scope `get_subtitles`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of library.take\_again

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `key` | path | yes | string | | |
| `id` | path | yes | integer | `0` to `9007199254740991` | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of library.take\_again

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of library.take\_again

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/library/unidentified` library.unidentified

List unidentified items

Items a source reports without an external id, which no search can serve, one page per call.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `lists`

Tells a page when a list it shows has changed, so that it reads the list again.

### `GET /api/lists/live` lists.live

Hear when a list changes

Says at which version each of the lists is\: when the stream opens, after each change, and at least every 15 seconds. A list shown at another version than the one said is read again. A list that is missing may not be read by the caller.

Access\: an API key with scope `view`, not counted as session activity

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of lists.live

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | yes | array of string | `1` to `64` items; one name=value per element | |

Answers of lists.live

| Status | Answer |
| --- | --- |
| 200 OK | an event stream (`text/event-stream`) of the events below |

Events of lists.live

| Event | Data |
| --- | --- |
| `lists` | [`ListsWord`](#shape-listsword) |

Errors of lists.live

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors), [`held_limit`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`accounts_unavailable`](#errors) |

### `GET /api/lists/now` lists.now

Ask at which version lists are

Answers once what lists.live says, for a client that cannot hold a stream open.

Access\: an API key with scope `view`, not counted as session activity

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of lists.now

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | yes | array of string | `1` to `64` items; one name=value per element | |

Answers of lists.now

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ListsWord`](#shape-listsword) |

Errors of lists.now

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`accounts_unavailable`](#errors) |

## Area `media_servers`

The media servers subflux asks to refresh after a write.

### `POST /api/media-servers` media\_servers.create

Add a media server

Stores a Plex or Jellyfin, which subflux asks to look again at each video it writes a subtitle for. One that does not answer is stored all the same, so try it with media\_servers.test first. The name you give it as id stays, and there can be 8 media servers. For Plex, api\_key is the token.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

Request body\: JSON [`ServerAddRequest`](#shape-serveraddrequest)

Parameters of media\_servers.create

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of media\_servers.create

| Status | Answer |
| --- | --- |
| 201 Created | JSON [`AddedDoc`](#shape-addeddoc) |

Errors of media\_servers.create

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`connections_full`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `DELETE /api/media-servers/{server}` media\_servers.delete

Remove a media server

Forgets the media server. Nothing changes in its library.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag, and `media_server_unknown` then means done

Parameters of media\_servers.delete

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `server` | path | yes | string | `1` to `32` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of media\_servers.delete

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of media\_servers.delete

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`media_server_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/media-servers/{server}` media\_servers.get

How a media server is set up

Everything about one media server but its key, of which it says whether it is there. Send tag as If-Match when you save or delete it.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Parameters of media\_servers.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `server` | path | yes | string | `1` to `32` bytes | |

Answers of media\_servers.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ServerSettingsDoc`](#shape-serversettingsdoc) |

Errors of media\_servers.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`media_server_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/media-servers` media\_servers.list

Media servers

Each configured media server with its type and its media\_server condition.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of media\_servers.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of media\_servers.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_MediaServerDoc`](#shape-list_mediaserverdoc) |

Errors of media\_servers.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/media-servers/{server}` media\_servers.save

Change a media server

Saves the media server whole; without an api\_key the stored one stays. With another url the api\_key has to be given again, except by an owner who has just signed in. The type cannot change.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `secret_retarget`.

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Request body\: JSON [`ServerSaveRequest`](#shape-serversaverequest)

Parameters of media\_servers.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `server` | path | yes | string | `1` to `32` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of media\_servers.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ServerSettingsDoc`](#shape-serversettingsdoc) |

Errors of media\_servers.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`media_server_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/media-servers/test` media\_servers.test

Try a media server

Reads the library folders of the media server you describe and says whether subflux finds its own media folders among them. Saves nothing. To try a stored one with changes, send its id and leave out api\_key\: the stored key is used. With another url that is for an owner who has just signed in; everybody else sends the api\_key.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `secret_retarget`.

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`ServerTestRequest`](#shape-servertestrequest)

Parameters of media\_servers.test

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of media\_servers.test

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`TestDoc`](#shape-testdoc) |

Errors of media\_servers.test

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`media_server_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `reach`

How subflux is reached from other machines.

### `GET /api/reach/exposure` reach.exposure

Whether strangers reach subflux unprotected

Why requests from public addresses count as a danger, and since when\: they came over plain HTTP, or through a proxy nobody has listed as trusted. No reason means that none was seen.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Answers of reach.exposure

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ExposureDoc`](#shape-exposuredoc) |

Errors of reach.exposure

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `readiness`

What subflux still needs before it finds subtitles.

### `GET /api/readiness` readiness.get

What is still missing

Says of each part of the setup, in the order they are needed, whether it is there and works\: the languages, a media source, a folder of it in which subflux can save, a subtitle site, and the address subflux is reached by. Without a source nothing is read, and without languages only the titles that have languages of their own are searched. Without a site you can still upload subtitles, and without an address subflux is reached by its number alone, with no passkeys and no single sign-on.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Answers of readiness.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`ReadinessDoc`](#shape-readinessdoc) |

Errors of readiness.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `releases`

Release names, as a search reads them.

### `GET /api/releases/compare` releases.compare

Compare two release names

How well a subtitle's release name fits a video's, as a search grades it, with each fact it goes by. It asks no site and needs no video. A search can know more than the names\: a file hash that matches makes any of them exact, and the frame rate counts when a site gives it.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of releases.compare

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `kind` | query | no | [`MediaKind`](#shape-mediakind) | | |
| `video` | query | yes | string | `1` to `255` bytes | |
| `subtitle` | query | yes | string | `1` to `255` bytes | |

Answers of releases.compare

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`CompareDoc`](#shape-comparedoc) |

Errors of releases.compare

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `rounds`

The searches each full scan of a source brought, and what came of them.

### `POST /api/rounds/{round}/drop` rounds.drop

Drop the rest of a round

Takes the videos of the round that are not searched yet out of the line. The next full scan brings them again. Sent once more it does nothing.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of rounds.drop

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `round` | path | yes | integer | `0` to `9007199254740991` | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of rounds.drop

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of rounds.drop

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `GET /api/rounds` rounds.list

List the rounds of searches

A round is the searches that one full scan of one source brought, the newest first, with what came of them. Settings that have everything searched anew, such as a new site, make one for each source too. A video whose search a person starts leaves its round. history.list with round lists the tries of one.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of rounds.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of rounds.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_RoundDoc`](#shape-list_rounddoc) |

Errors of rounds.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 503 Service Unavailable | [`sealing_key_unavailable`](#errors) |

## Area `searches`

What subflux searches now and next, and halting that.

### `GET /api/searches` searches.get

The searches from the line

What is searched now, with the sites that are asked for it, what comes next, how many videos are left, and the rounds they belong to. It holds what subflux searches by itself and what people asked for; a manual search and a download are jobs alone.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Answers of searches.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SearchesDoc`](#shape-searchesdoc) |

Errors of searches.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `POST /api/searches/pause` searches.pause

Halt the searches

subflux searches nothing by itself any more until searches.resume, also after a restart. What is being searched ends first. A search that a person starts runs all the same. What comes by itself waits, a new download first of all, and so does what library.rescan or other languages for a title bring. The sources are still read. searches\_paused stands in status.get once it has lasted for a day.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of searches.pause

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of searches.pause

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of searches.pause

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `POST /api/searches/resume` searches.resume

Let the searches go on

Ends searches.pause.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of searches.resume

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of searches.resume

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of searches.resume

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_barred`](#errors), [`round_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`not_lockable`](#errors), [`not_fetched`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

## Area `settings`

The settings of the app\: each section by itself, their history, and all of them as one file.

### `GET /api/settings/backups` settings.backups.get

Read the settings Backups

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.backups.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_BackupSettings`](#shape-view_backupsettings) |

Errors of settings.backups.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/backups` settings.backups.save

Save the settings Backups

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `keep_fewer_backups`.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.backups.save.check`](#post-apisettingsbackupscheck-settingsbackupssavecheck) takes the same request, changes nothing and says what this call would refuse; it warns with `save_deletes`

Request body\: JSON [`Save_BackupSettings_NoSecrets`](#shape-save_backupsettings_nosecrets)

Parameters of settings.backups.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.backups.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_BackupSettings`](#shape-view_backupsettings) |

Reasons of settings.backups.save

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.backups.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/backups/check` settings.backups.save.check

Check settings.backups.save

Takes what settings.backups.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_BackupSettings_NoSecrets`](#shape-save_backupsettings_nosecrets)

Parameters of settings.backups.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.backups.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Reasons of settings.backups.save.check

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.backups.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/changes` settings.changes

Page through the history of the settings

Answers who changed which fields and when, newest first. It never has a value. It holds the last 1,000 changes, and only those of sections that the caller may read.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Parameters of settings.changes

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of settings.changes

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_Change`](#shape-list_change) |

Errors of settings.changes

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/confirm` settings.confirm

Say that the settings are right

The app may go by its settings from now on. Where its data is older than its settings, and after a restore, the way back to an earlier state, a file or a new version has changed what it goes by, it deletes, trusts, shares and starts nothing by them until somebody has looked at them. Whoever says it needs what a save of every section needs, since a start value can delete as well. If-Match has the tag of the list of the sections. Read that list first and the values after it, and show them, also after stale\_version\: then nobody says yes to a value they have not seen. Once more changes nothing.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `keep_fewer_backups`.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of settings.confirm

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.confirm

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Reasons of settings.confirm

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.confirm

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/embedded_subtitles` settings.embedded\_subtitles.get

Read the settings Subtitles inside a video

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.embedded\_subtitles.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_EmbeddedSettings`](#shape-view_embeddedsettings) |

Errors of settings.embedded\_subtitles.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/embedded_subtitles` settings.embedded\_subtitles.save

Save the settings Subtitles inside a video

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.embedded_subtitles.save.check`](#post-apisettingsembedded_subtitlescheck-settingsembedded_subtitlessavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_EmbeddedSettings_NoSecrets`](#shape-save_embeddedsettings_nosecrets)

Parameters of settings.embedded\_subtitles.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.embedded\_subtitles.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_EmbeddedSettings`](#shape-view_embeddedsettings) |

Errors of settings.embedded\_subtitles.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/embedded_subtitles/check` settings.embedded\_subtitles.save.check

Check settings.embedded\_subtitles.save

Takes what settings.embedded\_subtitles.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_EmbeddedSettings_NoSecrets`](#shape-save_embeddedsettings_nosecrets)

Parameters of settings.embedded\_subtitles.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.embedded\_subtitles.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.embedded\_subtitles.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/export` settings.export

Take the settings away as a file

Answers one JSON file with every section, and the tables of the app that belong to its settings. No secret is in it, only which ones there were. It asks for the right of each section, and leaves out one that belongs to this installation when the caller may not read it.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.export

| Status | Answer |
| --- | --- |
| 200 OK | JSON any JSON value |

Reasons of settings.export

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.export

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/general` settings.general.get

Read the settings General

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.general.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_GeneralSettings`](#shape-view_generalsettings) |

Errors of settings.general.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/general` settings.general.save

Save the settings General

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.general.save.check`](#post-apisettingsgeneralcheck-settingsgeneralsavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_GeneralSettings_NoSecrets`](#shape-save_generalsettings_nosecrets)

Parameters of settings.general.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.general.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_GeneralSettings`](#shape-view_generalsettings) |

Errors of settings.general.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/general/check` settings.general.save.check

Check settings.general.save

Takes what settings.general.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_GeneralSettings_NoSecrets`](#shape-save_generalsettings_nosecrets)

Parameters of settings.general.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.general.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.general.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/import` settings.import

Bring a file of settings in

Takes a file that this app has written, all of it or nothing, in place of what is there. What belongs to this installation, such as its address, stays, and the values of the file are offered where the caller may save all of them. A field that is refused is named by its section, such as mail.port. It asks for the right of every other section, and for what a deletion asks for when a value of it deletes something. What the app deletes, trusts, shares or starts by a value that the file has changed waits until somebody confirms the settings. With the tag of settings.import.check it is refused for another file, and when anything has been saved since that check.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON any JSON value

Parameters of settings.import

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `tag` | query | no | string | `1` to `64` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.import

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Imported`](#shape-imported) |

Reasons of settings.import

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.import

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors), [`upload_over_cap`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_newer`](#errors), [`settings_file_too_old`](#errors), [`settings_file_breaks_rule`](#errors), [`secret_in_the_open`](#errors), [`target_unconfigured`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/import/check` settings.import.check

Say what a file of settings would change

Takes the file that settings.import takes, and saves nothing. It answers what would change, with the values that each section would have, what would be refused, what the new values delete, and which secrets somebody has to type. Where a value deletes something, the import asks for the right, the person or the recent sign-in that the deletion takes, and this call does not say whether the caller has them. It asks for the right to read each section beside the right to save it.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON any JSON value

Parameters of settings.import.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.import.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`CheckedFile`](#shape-checkedfile) |

Reasons of settings.import.check

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of settings.import.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors), [`upload_over_cap`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_newer`](#errors), [`settings_file_too_old`](#errors), [`settings_file_breaks_rule`](#errors), [`secret_in_the_open`](#errors), [`target_unconfigured`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/languages` settings.languages.get

Read the settings Languages

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.languages.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_LanguageSettings`](#shape-view_languagesettings) |

Errors of settings.languages.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/languages` settings.languages.save

Save the settings Languages

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.languages.save.check`](#post-apisettingslanguagescheck-settingslanguagessavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_LanguageSettings_NoSecrets`](#shape-save_languagesettings_nosecrets)

Parameters of settings.languages.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.languages.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_LanguageSettings`](#shape-view_languagesettings) |

Errors of settings.languages.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/languages/check` settings.languages.save.check

Check settings.languages.save

Takes what settings.languages.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_LanguageSettings_NoSecrets`](#shape-save_languagesettings_nosecrets)

Parameters of settings.languages.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.languages.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.languages.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/log` settings.log.get

Read the settings Log

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.log.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_LogSettings`](#shape-view_logsettings) |

Errors of settings.log.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/log` settings.log.save

Save the settings Log

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.log.save.check`](#post-apisettingslogcheck-settingslogsavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_LogSettings_NoSecrets`](#shape-save_logsettings_nosecrets)

Parameters of settings.log.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.log.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_LogSettings`](#shape-view_logsettings) |

Errors of settings.log.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/log/check` settings.log.save.check

Check settings.log.save

Takes what settings.log.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_LogSettings_NoSecrets`](#shape-save_logsettings_nosecrets)

Parameters of settings.log.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.log.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.log.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/metadata` settings.metadata.get

Read the settings Episode lists

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.metadata.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_MetadataSettings`](#shape-view_metadatasettings) |

Errors of settings.metadata.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/metadata` settings.metadata.save

Save the settings Episode lists

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.metadata.save.check`](#post-apisettingsmetadatacheck-settingsmetadatasavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_MetadataSettings_TokenSecret`](#shape-save_metadatasettings_tokensecret)

Parameters of settings.metadata.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.metadata.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_MetadataSettings`](#shape-view_metadatasettings) |

Errors of settings.metadata.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/metadata/check` settings.metadata.save.check

Check settings.metadata.save

Takes what settings.metadata.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_MetadataSettings_TokenSecret`](#shape-save_metadatasettings_tokensecret)

Parameters of settings.metadata.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.metadata.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.metadata.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/metadata/test` settings.metadata.test

Try the TMDB token

Asks TMDB whether it takes the token and says so. Saves nothing. A token you leave out is the stored one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_MetadataSettings_TokenSecret`](#shape-save_metadatasettings_tokensecret)

Parameters of settings.metadata.test

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.metadata.test

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`TestDoc`](#shape-testdoc) |

Errors of settings.metadata.test

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/post_processing` settings.post\_processing.get

Read the settings Clean-up of subtitles

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.post\_processing.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_CleanUpSettings`](#shape-view_cleanupsettings) |

Errors of settings.post\_processing.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/post_processing` settings.post\_processing.save

Save the settings Clean-up of subtitles

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.post_processing.save.check`](#post-apisettingspost_processingcheck-settingspost_processingsavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_CleanUpSettings_NoSecrets`](#shape-save_cleanupsettings_nosecrets)

Parameters of settings.post\_processing.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.post\_processing.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_CleanUpSettings`](#shape-view_cleanupsettings) |

Errors of settings.post\_processing.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/post_processing/check` settings.post\_processing.save.check

Check settings.post\_processing.save

Takes what settings.post\_processing.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_CleanUpSettings_NoSecrets`](#shape-save_cleanupsettings_nosecrets)

Parameters of settings.post\_processing.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.post\_processing.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.post\_processing.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/scan` settings.scan.get

Read the settings Timetable

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.scan.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_ScanSettings`](#shape-view_scansettings) |

Errors of settings.scan.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/scan` settings.scan.save

Save the settings Timetable

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.scan.save.check`](#post-apisettingsscancheck-settingsscansavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_ScanSettings_NoSecrets`](#shape-save_scansettings_nosecrets)

Parameters of settings.scan.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.scan.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_ScanSettings`](#shape-view_scansettings) |

Errors of settings.scan.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/scan/check` settings.scan.save.check

Check settings.scan.save

Takes what settings.scan.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_ScanSettings_NoSecrets`](#shape-save_scansettings_nosecrets)

Parameters of settings.scan.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.scan.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.scan.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/search` settings.search.get

Read the settings Search

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.search.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SearchSettings`](#shape-view_searchsettings) |

Errors of settings.search.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/search` settings.search.save

Save the settings Search

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.search.save.check`](#post-apisettingssearchcheck-settingssearchsavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_SearchSettings_NoSecrets`](#shape-save_searchsettings_nosecrets)

Parameters of settings.search.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.search.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SearchSettings`](#shape-view_searchsettings) |

Errors of settings.search.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`target_unconfigured`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/search/check` settings.search.save.check

Check settings.search.save

Takes what settings.search.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_SearchSettings_NoSecrets`](#shape-save_searchsettings_nosecrets)

Parameters of settings.search.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.search.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.search.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`target_unconfigured`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/sections` settings.sections

List the sections of the settings

Answers each section that the caller may read, without its values\: whether anybody has saved it, whether something of it is no longer valid, and whether a secret has to be typed again. It says as well what the app cannot work without and is not set now, and whether somebody has confirmed the settings\: until then the app deletes, trusts and shares nothing by them.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.sections

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Sections`](#shape-sections) |

Errors of settings.sections

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/settings/timing` settings.timing.get

Read the settings Timing

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

Answers of settings.timing.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_TimingSettings`](#shape-view_timingsettings) |

Errors of settings.timing.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/settings/timing` settings.timing.save

Save the settings Timing

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`settings.timing.save.check`](#post-apisettingstimingcheck-settingstimingsavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_TimingSettings_NoSecrets`](#shape-save_timingsettings_nosecrets)

Parameters of settings.timing.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.timing.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_TimingSettings`](#shape-view_timingsettings) |

Errors of settings.timing.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/settings/timing/check` settings.timing.save.check

Check settings.timing.save

Takes what settings.timing.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_TimingSettings_NoSecrets`](#shape-save_timingsettings_nosecrets)

Parameters of settings.timing.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of settings.timing.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of settings.timing.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `signin`

The settings of the app\: each section by itself, their history, and all of them as one file.

### `GET /api/signin/changes` signin.changes

Page through the history of the settings

Answers who changed which fields and when, newest first. It never has a value. It holds the last 1,000 changes, and only those of sections that the caller may read.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Parameters of signin.changes

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of signin.changes

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_Change`](#shape-list_change) |

Errors of signin.changes

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/signin/export` signin.export

Take the settings away as a file

Answers one JSON file with every section, and the tables of the app that belong to its settings. No secret is in it, only which ones there were. It asks for the right of each section, and leaves out one that belongs to this installation when the caller may not read it.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Answers of signin.export

| Status | Answer |
| --- | --- |
| 200 OK | JSON any JSON value |

Reasons of signin.export

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of signin.export

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 426 Upgrade Required | [`http11_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/signin/import` signin.import

Bring a file of settings in

Takes a file that this app has written, all of it or nothing, in place of what is there. What belongs to this installation, such as its address, stays, and the values of the file are offered where the caller may save all of them. A field that is refused is named by its section, such as mail.port. It asks for the right of every other section, and for what a deletion asks for when a value of it deletes something. What the app deletes, trusts, shares or starts by a value that the file has changed waits until somebody confirms the settings. With the tag of signin.import.check it is refused for another file, and when anything has been saved since that check.

Access\: a signed-in session with scope `owner`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON any JSON value

Parameters of signin.import

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `tag` | query | no | string | `1` to `64` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.import

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Imported`](#shape-imported) |

Reasons of signin.import

| Code | Reasons |
| --- | --- |
| `right_missing` | , and reasons not listed here |

Errors of signin.import

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`bad_query`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`right_missing`](#errors), [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors), [`upload_over_cap`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_newer`](#errors), [`settings_file_too_old`](#errors), [`settings_file_breaks_rule`](#errors), [`secret_in_the_open`](#errors), [`single_sign_on_in_use`](#errors), [`address_missing`](#errors), [`name_in_use`](#errors), [`proxy_in_use`](#errors), [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/signin/reach` signin.reach.get

Read the settings How subflux is reached

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Answers of signin.reach.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_ReachSettings`](#shape-view_reachsettings) |

Errors of signin.reach.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/signin/reach` signin.reach.save

Save the settings How subflux is reached

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: a signed-in session with scope `owner`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`signin.reach.save.check`](#post-apisigninreachcheck-signinreachsavecheck) takes the same request, changes nothing and says what this call would refuse; it warns with `people_stranded`, `proxy_is_gateway`

Request body\: JSON [`Save_ReachSettings_NoSecrets`](#shape-save_reachsettings_nosecrets)

Parameters of signin.reach.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.reach.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_ReachSettings`](#shape-view_reachsettings) |

Errors of signin.reach.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`name_in_use`](#errors), [`proxy_in_use`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/signin/reach/check` signin.reach.save.check

Check signin.reach.save

Takes what signin.reach.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: a signed-in session with scope `owner`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_ReachSettings_NoSecrets`](#shape-save_reachsettings_nosecrets)

Parameters of signin.reach.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.reach.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of signin.reach.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`name_in_use`](#errors), [`proxy_in_use`](#errors), [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/signin/sections` signin.sections

List the sections of the settings

Answers each section that the caller may read, without its values\: whether anybody has saved it, whether something of it is no longer valid, and whether a secret has to be typed again. It says as well what the app cannot work without and is not set now, and whether somebody has confirmed the settings\: until then the app deletes, trusts and shares nothing by them.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Answers of signin.sections

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Sections`](#shape-sections) |

Errors of signin.sections

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/signin/sign_in` signin.sign\_in.get

Read the settings Sign-in

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Answers of signin.sign\_in.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SignInSettings`](#shape-view_signinsettings) |

Errors of signin.sign\_in.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/signin/sign_in` signin.sign\_in.save

Save the settings Sign-in

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: a signed-in session with scope `owner`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`signin.sign_in.save.check`](#post-apisigninsign_incheck-signinsign_insavecheck) takes the same request, changes nothing and says what this call would refuse

Request body\: JSON [`Save_SignInSettings_NoSecrets`](#shape-save_signinsettings_nosecrets)

Parameters of signin.sign\_in.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.sign\_in.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SignInSettings`](#shape-view_signinsettings) |

Errors of signin.sign\_in.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/signin/sign_in/check` signin.sign\_in.save.check

Check signin.sign\_in.save

Takes what signin.sign\_in.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: a signed-in session with scope `owner`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_SignInSettings_NoSecrets`](#shape-save_signinsettings_nosecrets)

Parameters of signin.sign\_in.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.sign\_in.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of signin.sign\_in.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/signin/single_sign_on` signin.single\_sign\_on.get

Read the settings Single sign-on

Answers the section as it is, with the tag for its next save. Of each secret it says how it is, never what it is.

Access\: a signed-in session with scope `users`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `users`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

Answers of signin.single\_sign\_on.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SingleSignOnSettings`](#shape-view_singlesignonsettings) |

Errors of signin.single\_sign\_on.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `PUT /api/signin/single_sign_on` signin.single\_sign\_on.save

Save the settings Single sign-on

Saves the section whole and answers it as it is then. A secret that is left out or empty stays, and clear removes one.

Access\: a signed-in session with scope `owner`, after a recent full sign-in, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Check\: [`signin.single_sign_on.save.check`](#post-apisigninsingle_sign_oncheck-signinsingle_sign_onsavecheck) takes the same request, changes nothing and says what this call would refuse; it warns with `people_stranded`

Request body\: JSON [`Save_SingleSignOnSettings_ClientSecret`](#shape-save_singlesignonsettings_clientsecret)

Parameters of signin.single\_sign\_on.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.single\_sign\_on.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SingleSignOnSettings`](#shape-view_singlesignonsettings) |

Errors of signin.single\_sign\_on.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`single_sign_on_in_use`](#errors), [`address_missing`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/signin/single_sign_on/check` signin.single\_sign\_on.save.check

Check signin.single\_sign\_on.save

Takes what signin.single\_sign\_on.save takes and saves nothing. It answers which fields that call would refuse, which values cannot be chosen now, and what it warns of.

Access\: a signed-in session with scope `owner`, a person's own session and never an API key

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `owner`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it.

Adapter\: `settingsapi`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_SingleSignOnSettings_ClientSecret`](#shape-save_singlesignonsettings_clientsecret)

Parameters of signin.single\_sign\_on.save.check

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of signin.single\_sign\_on.save.check

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`Checked`](#shape-checked) |

Errors of signin.single\_sign\_on.save.check

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`auth_recent_auth_required`](#errors), [`auth_right_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`single_sign_on_in_use`](#errors), [`address_missing`](#errors), [`settings_file_foreign`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `sites`

The subtitle sites subflux searches, each with its login.

### `GET /api/sites/{site}` sites.get

How a site is set up

Everything about one site but its secrets, of which it says how each is. Send tag as If-Match when you save it.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Parameters of sites.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `site` | path | yes | string | `1` to `32` bytes | |

Answers of sites.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SiteSettings`](#shape-view_sitesettings) |

Errors of sites.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`site_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/sites` sites.list

Subtitle sites

Every site subflux knows, switched on or off, what a login there takes, whether it has one, and its condition if it has one. downloads is how many it still gives until a new day begins there, for a site that says so with each download\: OpenSubtitles does. It is absent until the first download after a start or a save, and after one the site refused. A site that is on without its login is not searched.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of sites.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of sites.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_SiteDoc`](#shape-list_sitedoc) |

Errors of sites.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/sites/{site}/resume` sites.resume

End a site's rest

subflux leaves a site alone for an hour after five failures, and for some minutes after it has refused its key. This ends both, so the next search asks the site again. A pause that the site itself has asked for stays. A site that has refused its key three times stays off until it is saved with another one or passes sites.test.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Parameters of sites.resume

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `site` | path | yes | string | `1` to `32` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sites.resume

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of sites.resume

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`site_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |

### `PUT /api/sites/{site}` sites.save

Change a site

Saves the site whole. A secret that is left out or empty stays, and clear removes one. With another user name the stored password is asked for again. The site with the lower priority wins between equally good subtitles.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Request body\: JSON [`Save_SiteSettings_SiteSecrets`](#shape-save_sitesettings_sitesecrets)

Parameters of sites.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `site` | path | yes | string | `1` to `32` bytes | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sites.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`View_SiteSettings`](#shape-view_sitesettings) |

Errors of sites.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`site_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/sites/{site}/test` sites.test

Try a site

Signs in at the site as you describe it and says whether that works. Saves nothing. A secret you leave out is the stored one.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`Save_SiteSettings_SiteSecrets`](#shape-save_sitesettings_sitesecrets)

Parameters of sites.test

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `site` | path | yes | string | `1` to `32` bytes | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sites.test

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`TestDoc`](#shape-testdoc) |

Errors of sites.test

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`site_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`secret_in_the_open`](#errors), [`settings_file_foreign`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `sources`

The media sources subflux reads its library from.

### `POST /api/sources` sources.create

Add a source

Stores a Sonarr or Radarr and starts to read it at once, without waiting for it\: sources.list says what came of that. One that does not answer is stored all the same, so try it with sources.test first. The name you give it as id stays, and there can be 16 sources.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

Request body\: JSON [`SourceAddRequest`](#shape-sourceaddrequest)

Parameters of sources.create

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Idempotency-Key` | header | yes | string | `24` to `257` characters; pattern `"^[\\x20-\\x7E]*$"` | |
| `Wire-Version` | header | yes | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sources.create

| Status | Answer |
| --- | --- |
| 201 Created | JSON [`AddedDoc`](#shape-addeddoc) |

Errors of sources.create

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_invalid`](#errors), [`idempotency_key_required`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`connections_full`](#errors), [`idempotency_in_flight`](#errors), [`idempotency_credential_changed`](#errors), [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`settings_file_foreign`](#errors), [`idempotency_key_reused`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors), [`idempotency_store_full`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `DELETE /api/sources/{source}` sources.delete

Remove a source

Forgets the source and takes the titles only it has out of the library; only\_here in sources.get counts them. Every subtitle file stays where it is. What people marked or chose for those titles is kept, and counts again when a source has them again.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag, and `source_unknown` then means done

Parameters of sources.delete

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sources.delete

| Status | Answer |
| --- | --- |
| 204 No Content | no body |

Errors of sources.delete

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/sources/{source}` sources.get

How a source is set up

Everything about one source but its API key, of which it says whether it is there. only\_here counts the titles no other source has. Send tag as If-Match when you save or delete the source.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Parameters of sources.get

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |

Answers of sources.get

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SourceSettingsDoc`](#shape-sourcesettingsdoc) |

Errors of sources.get

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/sources` sources.list

Media sources

Each configured source with its type, what it can do for each kind of title, and its condition if it has one. A source nobody has asked yet, or one that is switched off, has probed false and no kinds.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

Parameters of sources.list

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `cursor` | query | no | string | at most `1416` bytes | |
| `limit` | query | no | integer | `1` to `200` | |

Answers of sources.list

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`List_SourceDoc`](#shape-list_sourcedoc) |

Errors of sources.list

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`bad_query`](#errors), [`cursor_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`account_mismatch`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors), [`sealing_key_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `GET /api/sources/{source}/root-folders` sources.root\_folders

A source's root folders

The folders the source keeps its titles in, what each is called here, and whether it is there and takes a file, for its path mappings. Nothing is written to find that out. A source that is switched off, or was added a moment ago and is not read yet, answers source\_unknown.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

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

### `PUT /api/sources/{source}` sources.save

Change a source

Saves the source whole; without an api\_key the stored one stays. With another url the api\_key has to be given again, except by an owner who has just signed in. Another address or key can mean another installation, so the source is read whole again, and nothing is written for a title before the source has told that it is the same installation, or has named the title again. Change the address and the path mappings one after the other\: both at once is address\_first at path\_mappings. The type cannot change.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `secret_retarget`.

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same tag

Request body\: JSON [`SourceSaveRequest`](#shape-sourcesaverequest)

Parameters of sources.save

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `source` | path | yes | string | | |
| `If-Match` | header | yes | string | | |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sources.save

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`SourceSettingsDoc`](#shape-sourcesettingsdoc) |

Errors of sources.save

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`if_match_invalid`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`invalid_path`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 412 Precondition Failed | [`stale_version`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 422 Unprocessable Entity | [`address_first`](#errors), [`settings_file_foreign`](#errors) |
| 428 Precondition Required | [`if_match_required`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`secret_without_key`](#errors), [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

### `POST /api/sources/{source}/scan` sources.scan

Scan a source

Starts a full scan job of one source. Its videos are then looked at one after the other, and what they lack is searched.

Access\: an API key with scope `settings`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `settings` or `key` (HTTP bearer) with scope `settings`

Idempotency\: [`Idempotency-Key`](#idempotency-keys) required; window `86400` seconds

After a lost answer\: [`x-resend`](#sending-a-write-again) a client sends it again by itself, with the same key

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

### `POST /api/sources/test` sources.test

Try a source

Asks the source you describe who it is and says whether subflux can work with it. Saves nothing. To try a stored source with changes, send its id and leave out api\_key\: the stored key is used. With another url that is for an owner who has just signed in; everybody else sends the api\_key. It is a POST because a key does not belong into an address.

Access\: an API key with scope `connections`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `connections` or `key` (HTTP bearer) with scope `connections`

Person only\: Reachable only by a person's own session, stepped up where the row requires recent authentication, or by the owner's admin principal; by an API key only where the row takes keys and the app lets this one do it. Actions\: `secret_retarget`.

After a lost answer\: [`x-resend`](#sending-a-write-again) no client sends it again by itself

Request body\: JSON [`SourceTestRequest`](#shape-sourcetestrequest)

Parameters of sources.test

| Name | In | Required | Type | Constraints | Description |
| --- | --- | --- | --- | --- | --- |
| `Wire-Version` | header | no | string | `3` to `13` characters; pattern `"^[1-9][0-9]{0,5}\\.(?:0\|[1-9][0-9]{0,5})$"` | |
| `Account-Expect` | header | no | string | at least `2` characters; pattern `"^[\\x20-\\x7E]*$"` | The account the request was built for, as an RFC 9651 String\: the Account-Hint of the answer the screen was built from, "" signed out. Required on a write by a signed-in session; a write with no principal may omit it. A request authenticated by anything but a session must omit it. A malformed value, or one naming another account, is refused account\_mismatch. |

Answers of sources.test

| Status | Answer |
| --- | --- |
| 200 OK | JSON [`TestDoc`](#shape-testdoc) |

Errors of sources.test

| Status | Codes |
| --- | --- |
| 400 Bad Request | [`invalid_body`](#errors), [`bad_body`](#errors), [`idempotency_key_unsupported`](#errors), [`non_canonical_path`](#errors), [`forwarded_proto_required`](#errors) |
| 403 Forbidden | [`person_required`](#errors), [`host_not_allowed`](#errors), [`loopback_only`](#errors), [`auth_https_required`](#errors), [`cross_origin_refused`](#errors) |
| 404 Not Found | [`source_unknown`](#errors), [`not_found`](#errors) |
| 405 Method Not Allowed | [`method_not_allowed`](#errors) |
| 409 Conflict | [`wire_mismatch`](#errors), [`account_mismatch`](#errors) |
| 413 Request Entity Too Large | [`body_too_large`](#errors) |
| 415 Unsupported Media Type | [`unsupported_media_type`](#errors) |
| 429 Too Many Requests | [`rate_limited`](#errors) |
| 500 Internal Server Error | [`internal_error`](#errors), [`internal_not_run`](#errors) |
| 502 Bad Gateway | [`outcome_unknown`](#errors) |
| 503 Service Unavailable | [`store_damaged`](#errors), [`store_unavailable`](#errors) |
| 507 Insufficient Storage | [`store_full`](#errors) |

## Area `status`

The published state\: jobs, conditions and the health of the sites.

### `GET /api/status/codes/all` status.codes.all

Condition codes

Every condition code status.get may name, with its subject, level, urgency, facts and meaning, so a client meeting a code it does not know still learns how to rank and show it.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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

Jobs, conditions and sites

The newest 50 jobs, newest started first, with the count of all that have not ended, the active conditions and each site's health, at the boot id and seq they were read at.

Access\: an API key with scope `view`

Credentials\: `session` (cookie `__Host-subflux_session`) with scope `view` or `key` (HTTP bearer) with scope `view`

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
| `accounts_unavailable` | 503 | yes | yes | | [the error envelope](#the-error-envelope) | The service is unavailable. Try again shortly. |
| `address_first` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Save the new address first, and the path mappings once the source has been read whole. |
| `address_missing` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Save the address of subflux first\: the login service sends people back to it. |
| `auth_https_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | This needs HTTPS. |
| `auth_recent_auth_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Confirm it is you to continue. |
| `auth_right_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | A permission this needs is missing. |
| `backup_damaged` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Choose another backup. This one cannot be read. |
| `backup_folder_closed` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Let the app write into this folder, or choose another one. |
| `backup_folder_gone` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Mount the folder for the backups again, or choose another one. |
| `backup_newer` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Update the app to the version that made this backup, or choose another one. |
| `backup_not_agreed` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Ask the person about what the reason names, and send in agreed what the asks of this backup have for it. |
| `backup_older` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Only the version from before the update goes back to this state. Install it, and use the command on the server. |
| `backup_other_app` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Choose a backup that this app has made. |
| `backup_recent` | 429 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Use the backup that was made a moment ago, or wait for the time that is given. |
| `backup_running` | 409 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Wait until it is done. The state of the backups says when. |
| `backup_unknown` | 404 | yes | no | `backupapi` | [the error envelope](#the-error-envelope) | Read the list and the state of the backups again. |
| `bad_body` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Fix the request body as the fields describe, then resend it. |
| `bad_query` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Fix the query parameters as the fields describe, then resend the request. |
| `body_too_large` | 413 | yes | yes | | [the error envelope](#the-error-envelope) | Send a smaller request body. |
| `candidate_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Search again\: a candidate handle lives 15 minutes and starts one download. |
| `connections_full` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Delete one first\: there can be 16 sources and 8 media servers. |
| `cross_origin_refused` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Send the request from a page served by this server's own origin. |
| `cursor_invalid` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Read the list again from its first page, without a cursor. |
| `file_missing` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List the item again\: no subtitle of this name lies beside the video. |
| `file_unreadable` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Give subflux the right to read the file, or make it smaller than 16 MiB. |
| `format_unsupported` | 422 | yes | no | | [the error envelope](#the-error-envelope) | subflux reads SRT, ASS, SSA and WebVTT only. |
| `forwarded_proto_required` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Set the proxy to replace X-Forwarded-Proto with the scheme its client used, as exactly one field, and to take credentials only over its client's HTTPS. |
| `held_limit` | 429 | yes | yes | | [the error envelope](#the-error-envelope) | Wait for an open request or stream to end, then retry. |
| `host_not_allowed` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Add this request's host name to reach.names, or use a host name it lists. |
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
| `image_not_found` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Show the item without its image; the upstream has none. |
| `image_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Wait for the Retry-After delay, then retry. |
| `instance_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Read the item document for its current instance id. |
| `internal_error` | 500 | no | no | | [the error envelope](#the-error-envelope) | The request may have run\: check its result before sending it again; if it fails again, report its request id. |
| `internal_not_run` | 500 | yes | yes | | [the error envelope](#the-error-envelope) | The server failed before running the request, and nothing ran. Retry it; if it fails again, report its request id. |
| `invalid_body` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Fix the fields the error names, then send the request again. |
| `invalid_path` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Check the path's values; nothing is served at them. |
| `item_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List a root's items at /api/library/roots/{root}/items. |
| `job_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for running jobs to finish\: every stored job record in your bound is unfinished. |
| `job_not_cancellable` | 409 | yes | no | | [the error envelope](#the-error-envelope) | The job has ended or cannot stop; read its outcome instead. |
| `job_not_owned` | 403 | yes | no | | [the error envelope](#the-error-envelope) | Only the job's starter or an admin can cancel it. |
| `job_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List jobs at /api/jobs and /api/ended-jobs; a job is kept for 30 days after it ends, or until you have 1,000 newer ones. |
| `job_unrecorded` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry after the Retry-After delay; the job record could not be stored, so nothing started. |
| `loopback_only` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | Call this endpoint from the server's own host. |
| `media_denied` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Give the user subflux runs as the right to read and write the media folder, then retry. |
| `media_root_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry once the media root is mounted again; the media\_root condition names it. |
| `media_server_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List media servers at /api/media-servers. |
| `method_not_allowed` | 405 | no | no | | [the error envelope](#the-error-envelope) | Resend with a method the Allow header lists. |
| `name_fine` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Nothing to do\: every media server reads this name. |
| `name_in_use` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Open subflux by a name that stays, then save this again\: you are using one that would go. |
| `name_taken` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Look at both files and delete the one you do not want\: another file has the better name already. |
| `non_canonical_path` | 400 | yes | yes | | [the error envelope](#the-error-envelope) | Resend the path exactly as the API documents it, with no empty, "." or ".." segment, written or percent-encoded, no percent-encoded "/" or "\\" inside a segment, and every byte but a letter, a digit and -.\_\~\!\$\&'()\*+,;=\:\@ percent-encoded. |
| `not_automatic` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Take it to stay, without keep\_looking\: subflux would not take this subtitle by itself, or its language is locked. |
| `not_barred` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Read the item document\: never\_again lists what is barred and its ids. |
| `not_configured` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Finish setup in Settings, then retry. |
| `not_fetched` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Delete the file instead\: subflux did not fetch it from a site, so there is nothing to bar. |
| `not_found` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Check the path; nothing is served at it. |
| `not_lockable` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Lock a configured target and variant that a file of this item serves. |
| `order_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry after the next scan\: the episode order cannot be placed until then, because its series' episode list cannot be read now or the item names two series. |
| `outcome_unknown` | 502 | no | no | | [the error envelope](#the-error-envelope) | The request may have run. Read its result before you send it again. |
| `outside_root` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Map the video's folder into a media root in the source's path mappings. |
| `person_required` | 403 | yes | yes | | [the error envelope](#the-error-envelope) | This needs a person's signed-in session. |
| `preview_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Close another preview, then retry. |
| `preview_range` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Seek within 0 to 24 hours. |
| `preview_replaced` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Nothing to do\: a newer preview from the same user replaced this one. |
| `proposal_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Propose the sync again\: a proposal is kept 15 minutes after its job ends, for its starter. |
| `proxy_in_use` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Open port 29310 of subflux without the proxy, and save this there\: you came through a proxy it would no longer trust. |
| `rate_limited` | 429 | yes | yes | | [the error envelope](#the-error-envelope) | Wait for the Retry-After delay, then retry. |
| `rename_unsafe` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Rename the file yourself\: this share cannot do it without the danger of replacing another file. |
| `right_missing` | 403 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Use a key that has the right which the message names, or make the call as somebody who has it. An owner can give it. |
| `root_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List roots at /api/library/roots. |
| `round_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List the rounds at /api/rounds. |
| `scan_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for this source's queued scans to start, then retry. |
| `sealing_key_unavailable` | 503 | yes | yes | | [the error envelope](#the-error-envelope) | Wait for the server's sealing key to load, then retry. |
| `search_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Retry once an earlier search's candidates expire, 15 minutes after it; too many candidate searches are held. |
| `secret_in_the_open` | 422 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Leave this entry out\: its name is that of a secret, and it would stand in every backup as plain text. |
| `secret_without_key` | 503 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | The app runs without a key it can use, so it keeps no password. Put its key file right and start it again, or begin with a new key when the file is lost for good. A change that brings no new password can be saved now. |
| `settings_file_breaks_rule` | 422 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Change what breaks the rule in the app that has written the file, and take a new file from there. |
| `settings_file_foreign` | 422 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Choose a file of settings that this app has written. |
| `settings_file_newer` | 422 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Update this app to the version that has written the file, or to a newer one. Then bring the file in. |
| `settings_file_too_old` | 422 | yes | no | `settingsapi` | [the error envelope](#the-error-envelope) | Bring the file into a version of this app that can still read it, and take it away from there as a new file. |
| `single_sign_on_in_use` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Let the people who are linked to the login service use their passwords and passkeys again first\: send the mode alongside to /api/auth/sso/apply. |
| `site_off` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Switch this site on first, or pick another subtitle with instances.candidates. |
| `site_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List the subtitle sites at /api/sites. |
| `sound_unreadable` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Time the subtitle by the picture\: this video has no sound, or ffmpeg cannot read it in time. |
| `source_ambiguous` | 409 | yes | no | | [`Envelope.source_ambiguous`](#shape-envelopesource_ambiguous) | Name one of the sources its detail lists in the source query parameter. |
| `source_failed` | 502 | yes | no | | [the error envelope](#the-error-envelope) | Check the source's address and credentials; reason names the cause. |
| `source_reloading` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry in a few seconds; new settings are being applied to this source. |
| `source_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | List sources at /api/sources. |
| `source_unsupported` | 400 | yes | no | | [the error envelope](#the-error-envelope) | This source does not serve that kind of root. |
| `stale_version` | 412 | yes | no | | [the error envelope](#the-error-envelope) | Read the row again, reapply the change, and resend with the new tag. |
| `store_damaged` | 503 | yes | no | | [the error envelope](#the-error-envelope) | The server cannot read its data. Restore a backup, then send the request again. |
| `store_full` | 507 | yes | no | | [the error envelope](#the-error-envelope) | The disk with the server's data is full. Free some space on it, then send the request again. |
| `store_unavailable` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Wait for the server's data store to open, then retry. |
| `sync_capacity` | 429 | yes | no | | [the error envelope](#the-error-envelope) | Wait for queued sync jobs to finish, then retry. |
| `target_unconfigured` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Pick a target listed at /api/languages. |
| `timing_invalid` | 400 | yes | no | | [the error envelope](#the-error-envelope) | Keep offsets within six hours, scale within 0.9 to 1.1, and segments contiguous from 0. |
| `try_unknown` | 404 | yes | no | | [the error envelope](#the-error-envelope) | Name a line of /api/history that is delivered and not uploaded. |
| `unsupported_media_type` | 415 | yes | yes | | [the error envelope](#the-error-envelope) | Send the body as JSON, with Content-Type\: application/json. |
| `upload_over_cap` | 413 | no | no | | [the error envelope](#the-error-envelope) | The body went over its cap while the request ran, so part of it may have taken effect. Read the result, then send a smaller body. |
| `variant_unserved` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Pick a variant the target lists and the candidate's flags serve. |
| `video_gone` | 409 | yes | no | | [the error envelope](#the-error-envelope) | Rescan the title\: its source still lists a video that is no longer there. |
| `video_unreadable` | 422 | yes | no | | [the error envelope](#the-error-envelope) | Check that the video plays\: ffmpeg could not read it. |
| `wire_mismatch` | 409 | yes | yes | | [the error envelope](#the-error-envelope) | Reload the page, or update the program\: it was built for a version of the API this server does not have. |
| `write_pending` | 503 | yes | no | | [the error envelope](#the-error-envelope) | Retry in a few seconds; a write to this file is finishing. |

## Shapes

### Shape `AddedDoc`

An answer may carry members not listed here; a client ignores them.

Members of AddedDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `id` | string | yes | |
| `tag` | string | yes | |

### Shape `Agreement`

Type\: one of `"unknown"`, `"same"`, `"differs"`

### Shape `AskState`

Type\: one of `"asked"`, `"answered"`, `"failed"`

### Shape `AttemptRefusal`

Type\: one of `""`, `"different_cut"`, `"format_unsupported"`, `"different_episode"`, `"episode_count"`, `"order_undetermined"`, `"file_undetermined"`, `"identity_unconfirmed"`, `"reference_unread"`, `"fetch_gone"`, `"fetch_failed"`, `"write_failed"`

### Shape `BackupAsked`

An answer may carry members not listed here; a client ignores them.

Members of BackupAsked

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `asked` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `BackupAttempt`

An answer may carry members not listed here; a client ignores them.

Members of BackupAttempt

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `attempt` | string | yes | `1` to `255` bytes |
| `began` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `ended` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `failed` | [`BackupTrouble`](#shape-backuptrouble) | no | |
| `fields` | array of [`Fault`](#shape-fault) | no | |
| `run` | string | no | `1` to `255` bytes |
| `settings` | [`Imported`](#shape-imported) | no | |

### Shape `BackupBack`

A member not listed here is refused.

Members of BackupBack

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `agreed` | array of string or null | no | |
| `state` | string | yes | `1` to `255` bytes |
| `wish` | string | no | `16` to `64` bytes |

### Shape `BackupChange`

An answer may carry members not listed here; a client ignores them.

Members of BackupChange

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `asked` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `by` | string | yes | |
| `ended` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `file` | string | no | |
| `refused` | [`BackupOutcome`](#shape-backupoutcome) | no | |
| `run` | string | no | `1` to `255` bytes |
| `state` | string | no | `1` to `255` bytes |
| `wish` | string | no | `16` to `64` bytes |

### Shape `BackupCondition`

Type\: one of `"backup_folder_gone"`, `"backup_failed"`, `"backup_late"`, `"backup_old_stay"`

### Shape `BackupFile`

An answer may carry members not listed here; a client ignores them.

Members of BackupFile

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `bytes` | integer | yes | `0` to `9007199254740991` |
| `file` | string | yes | |
| `name` | string | yes | |

### Shape `BackupFolder`

An answer may carry members not listed here; a client ignores them.

Members of BackupFolder

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `folder` | string | yes | at most `255` bytes |
| `same_disk` | boolean | yes | |

### Shape `BackupFolders`

An answer may carry members not listed here; a client ignores them.

Members of BackupFolders

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `chosen` | string | no | at most `255` bytes |
| `folders` | array of [`BackupFolder`](#shape-backupfolder) or null | yes | |
| `gone` | boolean | yes | |

### Shape `BackupMove`

A member not listed here is refused.

Members of BackupMove

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `folder` | string | yes | at most `255` bytes |

### Shape `BackupOutcome`

Type\: one of `"too_late"`, `"cut_short"`, `"unknown"`, `"newer"`, `"older"`, `"damaged"`, `"foreign"`, `"today_unreadable"`, `"no_room"`, `"folder_gone"`, `"withdrawn"`, `"failed"`

### Shape `BackupPast`

An answer may carry members not listed here; a client ignores them.

Members of BackupPast

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `by` | [`BackupReplacer`](#shape-backupreplacer) | yes | |
| `files` | array of string or null | yes | |
| `refused` | [`BackupRefused`](#shape-backuprefused) | no | |
| `state` | string | yes | `1` to `255` bytes |
| `until` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `BackupRefused`

Type\: one of `"backup_newer"`, `"backup_older"`, `"backup_damaged"`, `"backup_other_app"`

### Shape `BackupReplaced`

An answer may carry members not listed here; a client ignores them.

Members of BackupReplaced

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `states` | array of [`BackupPast`](#shape-backuppast) or null | yes | |
| `unread` | boolean | yes | |

### Shape `BackupReplacer`

Type\: one of `"update"`, `"restore"`, `"back"`, `"reset"`

### Shape `BackupRestore`

A member not listed here is refused.

Members of BackupRestore

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `agreed` | array of string or null | no | |
| `files` | array of string | no | `1` to `100` items |
| `run` | string | yes | `1` to `255` bytes |
| `wish` | string | no | `16` to `64` bytes |

### Shape `BackupRun`

An answer may carry members not listed here; a client ignores them.

Members of BackupRun

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `asks` | array of string or null | yes | |
| `by` | string | yes | |
| `counts` | map of string to integer or null | yes | |
| `files` | array of [`BackupFile`](#shape-backupfile) or null | yes | |
| `made` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `missing` | array of string or null | yes | |
| `refused` | [`BackupRefused`](#shape-backuprefused) | no | |
| `run` | string | yes | `1` to `255` bytes |
| `unchanged_since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `version` | string | yes | |
| `why` | [`BackupWhy`](#shape-backupwhy) | yes | |
| `without` | array of string or null | yes | |

### Shape `BackupRuns`

An answer may carry members not listed here; a client ignores them.

Members of BackupRuns

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `others_can_change` | boolean | yes | |
| `others_can_read` | boolean | yes | |
| `runs` | array of [`BackupRun`](#shape-backuprun) or null | yes | |
| `same_disk` | boolean | yes | |

### Shape `BackupSettings`

An answer may carry members not listed here; a client ignores them.

Members of BackupSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `by_hand` | integer | yes | `0` to `1000` |
| `by_key` | integer | yes | `0` to `1000` |
| `hour` | integer | yes | `0` to `23` |
| `nightly` | integer | yes | `0` to `1000` |

### Shape `BackupSettingsInput`

A member not listed here is refused.

Members of BackupSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `by_hand` | integer | yes | `0` to `1000` |
| `by_key` | integer | yes | `0` to `1000` |
| `hour` | integer | yes | `0` to `23` |
| `nightly` | integer | yes | `0` to `1000` |

### Shape `BackupState`

An answer may carry members not listed here; a client ignores them.

Members of BackupState

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `change` | [`BackupChange`](#shape-backupchange) | no | |
| `conditions` | array of [`BackupCondition`](#shape-backupcondition) or null | yes | |
| `counts` | map of string to integer or null | yes | |
| `last_failed` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `last_good` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `restart_note` | string | no | |
| `running` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `time_zone` | string | no | |

### Shape `BackupTrouble`

Type\: one of `"running"`, `"not_kept"`, `"folder_gone"`, `"no_room"`, `"damaged"`, `"refused"`, `"unknown"`, `"store_lost"`, `"failed"`

### Shape `BackupWhy`

Type\: one of `"nightly"`, `"by_hand"`, `"by_key"`, `"unknown"`

### Shape `BarredDoc`

An answer may carry members not listed here; a client ignores them.

Members of BarredDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `id` | integer | yes | `0` to `9007199254740991` |
| `release` | string | yes | |
| `since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `site` | string | yes | |
| `target` | string | yes | |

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
| `reason` | string | yes | |
| `release` | string | yes | |
| `site` | string | yes | |
| `why_not` | [`WhyNot`](#shape-whynot) | yes | |

### Shape `CandidateList`

An answer may carry members not listed here; a client ignores them.

Members of CandidateList

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`CandidateDoc`](#shape-candidatedoc) or null | yes | |
| `sites` | array of [`SiteAnswerDoc`](#shape-siteanswerdoc) or null | yes | |
| `total` | integer | yes | `0` to `9007199254740991` |
| `until` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `CandidatesRequest`

A member not listed here is refused.

Members of CandidatesRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `target` | string | yes | |

### Shape `Change`

An answer may carry members not listed here; a client ignores them.

Members of Change

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `by` | string | yes | |
| `fields` | array of string or null | yes | |
| `id` | string | yes | |
| `section` | string | yes | |

### Shape `ChangedTable`

An answer may carry members not listed here; a client ignores them.

Members of ChangedTable

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `added` | integer | yes | `0` to `9007199254740991` |
| `name` | string | yes | |
| `removed` | integer | yes | `0` to `9007199254740991` |

### Shape `Checked`

An answer may carry members not listed here; a client ignores them.

Members of Checked

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `fields` | map of string to [`CheckedField`](#shape-checkedfield) or null | yes | |
| `warnings` | array of [`CheckedWarning`](#shape-checkedwarning) or null | yes | |

### Shape `CheckedField`

An answer may carry members not listed here; a client ignores them.

Members of CheckedField

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `closed` | array of [`ClosedValue`](#shape-closedvalue) | no | |
| `code` | string | no | |
| `range` | [`EnvelopeRange`](#shape-enveloperange) | no | |

### Shape `CheckedFile`

An answer may carry members not listed here; a client ignores them.

Members of CheckedFile

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `absent` | array of string or null | yes | |
| `after` | map of string to any JSON value or null | yes | |
| `changed` | map of string to array of string or null or null | yes | |
| `fields` | map of string to [`CheckedField`](#shape-checkedfield) or null | yes | |
| `kept` | array of string or null | yes | |
| `secrets_missing` | array of string or null | yes | |
| `sections` | array of string or null | yes | |
| `tables` | array of [`ChangedTable`](#shape-changedtable) or null | yes | |
| `tag` | string | yes | |
| `unknown` | map of string to integer or null | yes | |
| `warnings` | array of [`CheckedWarning`](#shape-checkedwarning) or null | yes | |

### Shape `CheckedWarning`

An answer may carry members not listed here; a client ignores them.

Members of CheckedWarning

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `count` | integer | no | `-2147483648` to `2147483647` |
| `field` | string | no | |
| `oldest_at` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `ChooseFileRequest`

A member not listed here is refused.

Members of ChooseFileRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `file` | string | no | `1` to `255` bytes |
| `none` | boolean | no | |

### Shape `ClaimantDoc`

An answer may carry members not listed here; a client ignores them.

Members of ClaimantDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `source` | string | yes | |
| `title` | string | yes | |

### Shape `CleanUpSettings`

An answer may carry members not listed here; a client ignores them.

Members of CleanUpSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clean_whitespace` | boolean | yes | |
| `normalize_line_endings` | boolean | yes | |
| `normalize_utf8` | boolean | yes | |
| `remove_empty` | boolean | yes | |
| `strip_hi` | boolean | yes | |
| `strip_tags` | boolean | yes | |

### Shape `CleanUpSettingsInput`

A member not listed here is refused.

Members of CleanUpSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clean_whitespace` | boolean | yes | |
| `normalize_line_endings` | boolean | yes | |
| `normalize_utf8` | boolean | yes | |
| `remove_empty` | boolean | yes | |
| `strip_hi` | boolean | yes | |
| `strip_tags` | boolean | yes | |

### Shape `ClientSecret`

A member not listed here is refused.

Members of ClientSecret

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `client_secret` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |

### Shape `CloseNameDoc`

An answer may carry members not listed here; a client ignores them.

Members of CloseNameDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `class` | [`LanguageClass`](#shape-languageclass) | yes | |
| `closeness` | [`LanguageCloseness`](#shape-languagecloseness) | yes | |
| `name` | string | yes | |
| `tag` | string | yes | |

### Shape `ClosedValue`

An answer may carry members not listed here; a client ignores them.

Members of ClosedValue

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `value` | any JSON value | yes | |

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

### Shape `CompareDoc`

An answer may carry members not listed here; a client ignores them.

Members of CompareDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `facts` | [`FactsDoc`](#shape-factsdoc) | yes | |
| `fit` | [`Fit`](#shape-fit) | yes | |

### Shape `Condition`

An answer may carry members not listed here; a client ignores them.

Members of Condition

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | [`ConditionCode`](#shape-conditioncode) | yes | |
| `facts` | [`Facts`](#shape-facts) | no | |
| `id` | string | yes | |
| `level` | [`Level`](#shape-level) | yes | |
| `seen` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `ConditionCode`

Type\: one of `"store"`, `"job_records"`, `"admin_socket"`, `"restart_pending"`, `"searches_paused"`, `"pending_writes"`, `"site"`, `"site_data"`, `"source"`, `"series_order"`, `"media_server"`, `"media_root"`, `"media_folder"`, `"key_file_missing"`, `"key_file_foreign"`, `"key_file_unusable"`, `"key_file_older"`, `"data_reach_wide"`, `"store_lost"`, `"store_end_unknown"`, `"store_gone"`, `"store_damaged"`, `"store_saves_failing"`, `"store_limit_reached"`, `"store_limit_near"`, `"store_disk_low"`, `"store_log_long"`, `"backup_folder_gone"`, `"backup_failed"`, `"backup_late"`, `"backup_old_stay"`, `"settings_invalid"`, `"settings_unconfirmed"`, `"tls_root_expiring"`, `"tls_reissue_failed"`, `"tls_leaf_file_unwritten"`, `"tls_candidate_root_invalid"`, `"tls_files_failing"`, `"tls_files_expiring"`, `"trusted_proxies_refused"`, `"trusted_proxies_unverifiable"`, `"host_list_refused"`, `"host_list_empty"`, `"host_setting_refused"`, `"login_service_silent"`, `"login_service_not_asked"`, or a value a later version adds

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

### Shape `DayTallyDoc`

An answer may carry members not listed here; a client ignores them.

Members of DayTallyDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `added` | integer | yes | `0` to `9007199254740991` |
| `day` | string | yes | |
| `refused` | integer | yes | `0` to `9007199254740991` |
| `replaced` | integer | yes | `0` to `9007199254740991` |
| `retimed` | integer | yes | `0` to `9007199254740991` |

### Shape `DecisionDoc`

An answer may carry members not listed here; a client ignores them.

Members of DecisionDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `action` | [`TimingAction`](#shape-timingaction) | yes | |
| `skip` | [`TimingSkip`](#shape-timingskip) | yes | |

### Shape `DeleteFilesRequest`

A member not listed here is refused.

Members of DeleteFilesRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`FileAt`](#shape-fileat) | yes | `1` to `500` items |

### Shape `DeletedFileDoc`

An answer may carry members not listed here; a client ignores them.

Members of DeletedFileDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `error` | [`RefusalDoc`](#shape-refusaldoc) or null | yes | |
| `id` | [`FileRefDoc`](#shape-filerefdoc) | yes | |

### Shape `DeletedFilesDoc`

An answer may carry members not listed here; a client ignores them.

Members of DeletedFilesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`DeletedFileDoc`](#shape-deletedfiledoc) or null | yes | |

### Shape `DownloadRequest`

A member not listed here is refused.

Members of DownloadRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `handle` | string | yes | |
| `keep_looking` | boolean | no | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |

### Shape `Effect`

Type\: one of `"deletes"`, `"trusts"`, `"shares"`, `"starts"`

### Shape `EmbeddedSettings`

An answer may carry members not listed here; a client ignores them.

Members of EmbeddedSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `ignore_codecs` | array of string or null | yes | |

### Shape `EmbeddedSettingsInput`

A member not listed here is refused.

Members of EmbeddedSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `ignore_codecs` | array of string or null | yes | |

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

### Shape `Envelope.not_fetched`

An answer may carry members not listed here; a client ignores them.

Members of Envelope.not\_fetched

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | `"not_fetched"` | yes | |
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
| `last_seen` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `reasons` | array of [`ExposureReason`](#shape-exposurereason) or null | yes | |
| `since` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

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

### Shape `Fault`

An answer may carry members not listed here; a client ignores them.

Members of Fault

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `path` | string | yes | |
| `range` | [`EnvelopeRange`](#shape-enveloperange) | no | |

### Shape `FileAt`

A member not listed here is refused.

Members of FileAt

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `id` | [`FileRefDocInput`](#shape-filerefdocinput) | yes | |
| `tag` | string | yes | `18` to `37` bytes |

### Shape `FileDoc`

An answer may carry members not listed here; a client ignores them.

Members of FileDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `better_name` | string | no | |
| `flags` | [`FlagsDoc`](#shape-flagsdoc) | yes | |
| `locked` | boolean | yes | |
| `managed` | boolean | yes | |
| `ordinal` | integer | no | `0` to `9007199254740991` |
| `provenance` | [`ProvenanceDoc`](#shape-provenancedoc) or null | yes | |
| `ref` | [`FileRefDoc`](#shape-filerefdoc) | yes | |
| `size_bytes` | integer | no | `0` to `9007199254740991` |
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

Type\: one of `"outside"`, `"unavailable"`, `"found"`, `"missing"`, `"read_only"`

### Shape `GeneralSettings`

An answer may carry members not listed here; a client ignores them.

Members of GeneralSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `time_zone` | string | yes | at most `64` bytes |

### Shape `GeneralSettingsInput`

A member not listed here is refused.

Members of GeneralSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `time_zone` | string | yes | at most `64` bytes |

### Shape `HistoryDaysDoc`

An answer may carry members not listed here; a client ignores them.

Members of HistoryDaysDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `days` | array of [`DayTallyDoc`](#shape-daytallydoc) or null | yes | |
| `sites` | array of [`SiteTallyDoc`](#shape-sitetallydoc) or null | yes | |

### Shape `HistoryDoc`

An answer may carry members not listed here; a client ignores them.

Members of HistoryDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `attempt` | integer | yes | `0` to `9007199254740991` |
| `delivered` | boolean | yes | |
| `id` | integer | yes | `0` to `9007199254740991` |
| `instance` | string | no | |
| `items` | array of string or null | yes | |
| `owner_id` | integer | yes | `-1` to `9007199254740991` |
| `provenance` | [`ProvenanceDoc`](#shape-provenancedoc) | yes | |
| `refusal` | [`AttemptRefusal`](#shape-attemptrefusal) | yes | |
| `replaced` | [`ProvenanceDoc`](#shape-provenancedoc) | no | |
| `replaced_id` | integer | no | `0` to `9007199254740991` |
| `retimed` | boolean | yes | |
| `round` | integer | no | `0` to `9007199254740991` |
| `run` | string | yes | |
| `target` | string | yes | |
| `title` | string | no | |
| `variant` | [`SubtitleVariant`](#shape-subtitlevariant) | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `Imported`

An answer may carry members not listed here; a client ignores them.

Members of Imported

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `absent` | array of string or null | yes | |
| `changed` | map of string to array of string or null or null | yes | |
| `kept` | array of string or null | yes | |
| `secrets_missing` | array of string or null | yes | |
| `sections` | array of string or null | yes | |
| `unknown` | map of string to integer or null | yes | |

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
| `never_again` | array of [`BarredDoc`](#shape-barreddoc) or null | yes | |
| `original_lang` | string | yes | |
| `root` | [`RootDoc`](#shape-rootdoc) | yes | |
| `unclear` | array of [`UnclearDoc`](#shape-uncleardoc) or null | yes | |
| `unparsed` | array of string or null | yes | |
| `unread` | [`Unread`](#shape-unread) | no | |
| `unwritable` | boolean | yes | |
| `video_name` | string | no | |
| `waits` | array of [`WaitDoc`](#shape-waitdoc) or null | yes | |
| `wanted_by` | [`WantedBy`](#shape-wantedby) | yes | |
| `writing` | array of string or null | yes | |

### Shape `ItemFilesDoc`

An answer may carry members not listed here; a client ignores them.

Members of ItemFilesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `embedded` | array of [`TrackDoc`](#shape-trackdoc) or null | yes | |
| `files` | array of [`FileDoc`](#shape-filedoc) or null | yes | |
| `instance` | string | yes | |
| `key` | string | yes | |
| `unread` | [`Unread`](#shape-unread) | no | |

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
| `numbering` | [`NumberingDoc`](#shape-numberingdoc) or null | yes | |
| `source_numbering` | [`NumberingDoc`](#shape-numberingdoc) | no | |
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
| `found` | integer | yes | `0` to `9007199254740991` |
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

### Shape `JobFileDoc`

An answer may carry members not listed here; a client ignores them.

Members of JobFileDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `confidence` | number | no | |
| `file` | [`FileRefDoc`](#shape-filerefdoc) | yes | |
| `offset_ms` | integer | no | `-21600000` to `21600000` |
| `result` | string | yes | |

### Shape `JobFilesDoc`

An answer may carry members not listed here; a client ignores them.

Members of JobFilesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `files` | array of [`JobFileDoc`](#shape-jobfiledoc) or null | yes | |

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

### Shape `KeyState`

Type\: one of `"usable"`, `"again"`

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

### Shape `LackingDoc`

An answer may carry members not listed here; a client ignores them.

Members of LackingDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `videos` | integer | yes | `0` to `9007199254740991` |

### Shape `LanguageClass`

Type\: one of `"exact"`, `"substitute"`, `"manual_only"`, `"unrelated"`

### Shape `LanguageCloseness`

Type\: one of `"identical"`, `"same_language"`, `"other_region"`, `"intelligible"`, `"other_script"`, `"unrelated"`

### Shape `LanguageSettings`

An answer may carry members not listed here; a client ignores them.

Members of LanguageSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `close_varieties` | boolean | yes | |
| `default` | array of [`Wanted`](#shape-wanted) or null | yes | |
| `rules` | array of [`Rule`](#shape-rule) or null | yes | |
| `tagged` | array of [`TagRule`](#shape-tagrule) or null | yes | |

### Shape `LanguageSettingsInput`

A member not listed here is refused.

Members of LanguageSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `close_varieties` | boolean | yes | |
| `default` | array of [`WantedInput`](#shape-wantedinput) or null | yes | |
| `rules` | array of [`RuleInput`](#shape-ruleinput) or null | yes | |
| `tagged` | array of [`TagRuleInput`](#shape-tagruleinput) or null | yes | |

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

### Shape `List_Change`

An answer may carry members not listed here; a client ignores them.

Members of List\_Change

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`Change`](#shape-change) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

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

### Shape `List_ItemFilesDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_ItemFilesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`ItemFilesDoc`](#shape-itemfilesdoc) or null | yes | |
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

### Shape `List_JobDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_JobDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`JobDoc`](#shape-jobdoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_MediaServerDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_MediaServerDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`MediaServerDoc`](#shape-mediaserverdoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_RoundDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_RoundDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`RoundDoc`](#shape-rounddoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_SiteDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_SiteDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`SiteDoc`](#shape-sitedoc) or null | yes | |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `List_SourceDoc`

An answer may carry members not listed here; a client ignores them.

Members of List\_SourceDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`SourceDoc`](#shape-sourcedoc) or null | yes | |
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

### Shape `ListsWord`

An answer may carry members not listed here; a client ignores them.

Members of ListsWord

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | map of string to string or null | yes | |

### Shape `LockRequest`

A member not listed here is refused.

Members of LockRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `locked` | boolean | yes | |

### Shape `LogFormat`

Type\: one of `"json"`, `"text"`

### Shape `LogLevel`

Type\: one of `"debug"`, `"info"`, `"warn"`, `"error"`

### Shape `LogOrder`

Type\: one of `"-seq"`, `"seq"`

### Shape `LogSettings`

An answer may carry members not listed here; a client ignores them.

Members of LogSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `format` | [`LogFormat`](#shape-logformat) | yes | |
| `level` | [`LogLevel`](#shape-loglevel) | yes | |

### Shape `LogSettingsInput`

A member not listed here is refused.

Members of LogSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `format` | [`LogFormat`](#shape-logformat) | yes | |
| `level` | [`LogLevel`](#shape-loglevel) | yes | |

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
| `enabled` | boolean | yes | |
| `id` | string | yes | `1` to `32` bytes |
| `type` | [`ServerType`](#shape-servertype) | yes | |

### Shape `MetadataSettings`

An answer may carry members not listed here; a client ignores them.

### Shape `MetadataSettingsInput`

A member not listed here is refused.

### Shape `NameDoc`

An answer may carry members not listed here; a client ignores them.

Members of NameDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `close` | array of [`CloseNameDoc`](#shape-closenamedoc) or null | yes | |
| `name` | string | yes | |
| `tag` | string | yes | |

### Shape `NoSecrets`

A member not listed here is refused.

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

### Shape `Options`

An answer may carry members not listed here; a client ignores them.

Members of Options

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `include_ai_translated` | boolean | yes | |
| `include_machine_translated` | boolean | yes | |
| `use_hash` | boolean | yes | |

### Shape `OptionsInput`

A member not listed here is refused.

Members of OptionsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `include_ai_translated` | boolean | yes | |
| `include_machine_translated` | boolean | yes | |
| `use_hash` | boolean | yes | |

### Shape `OrderDoc`

An answer may carry members not listed here; a client ignores them.

Members of OrderDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `default` | boolean | yes | |
| `id` | string | yes | |
| `label` | string | yes | |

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

### Shape `PathMappingDoc`

An answer may carry members not listed here; a client ignores them.

Members of PathMappingDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `from` | string | yes | `1` to `4096` bytes |
| `to` | string | yes | `1` to `4096` bytes |

### Shape `PathMappingDocInput`

A member not listed here is refused.

Members of PathMappingDocInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `from` | string | yes | `1` to `4096` bytes |
| `to` | string | yes | `1` to `4096` bytes |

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
| `release` | string | yes | |
| `site` | string | yes | |
| `timing` | [`OutcomeDoc`](#shape-outcomedoc) | no | |
| `uploaded` | boolean | yes | |

### Shape `ProviderAnswer`

Type\: one of `"answered"`, `"paused"`, `"disabled"`, `"failed"`, `"not_asked"`

### Shape `ProviderHealth`

Type\: one of `"ok"`, `"degraded"`, `"disabled"`

### Shape `RangeUnit`

Type\: one of `"value"`, `"characters"`, `"bytes"`, `"items"`

### Shape `ReachSettings`

An answer may carry members not listed here; a client ignores them.

Members of ReachSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `address` | string | yes | |
| `names` | array of string or null | yes | |
| `trusted_proxies` | array of string or null | yes | |

### Shape `ReachSettingsInput`

A member not listed here is refused.

Members of ReachSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `address` | string | yes | |
| `names` | array of string or null | yes | |
| `trusted_proxies` | array of string or null | yes | |

### Shape `Readiness`

Type\: one of `"missing"`, `"off"`, `"waiting"`, `"refused"`, `"ready"`

### Shape `ReadinessDoc`

An answer may carry members not listed here; a client ignores them.

Members of ReadinessDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `address` | [`Readiness`](#shape-readiness) | yes | |
| `folders` | [`Readiness`](#shape-readiness) | yes | |
| `languages` | [`Readiness`](#shape-readiness) | yes | |
| `sites` | [`Readiness`](#shape-readiness) | yes | |
| `sources` | [`Readiness`](#shape-readiness) | yes | |

### Shape `RefusalDoc`

An answer may carry members not listed here; a client ignores them.

Members of RefusalDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `code` | string | yes | |
| `message` | string | yes | |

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

### Shape `ResyncRequest`

A member not listed here is refused.

Members of ResyncRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `items` | array of [`FileAt`](#shape-fileat) | yes | `1` to `500` items |
| `method` | [`SyncMethod`](#shape-syncmethod) | yes | |

### Shape `RootDoc`

An answer may carry members not listed here; a client ignores them.

Members of RootDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `alt_titles` | array of string or null | yes | |
| `counts` | array of [`CoverageCountDoc`](#shape-coveragecountdoc) or null | yes | |
| `excluded` | boolean | yes | |
| `external` | [`ExternalIDsDoc`](#shape-externalidsdoc) | yes | |
| `has_history` | boolean | yes | |
| `key` | string | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `link` | string | no | |
| `order` | [`OrderDoc`](#shape-orderdoc) | no | |
| `original_lang` | string | no | |
| `own_languages` | array of [`Wanted`](#shape-wanted) or null | yes | |
| `source` | string | yes | |
| `tag_labels` | array of string or null | yes | |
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
| `counts` | map of string to map of string to integer or null | no | |
| `counts_more` | array of string | no | |
| `items` | array of [`RootDoc`](#shape-rootdoc) or null | yes | |
| `missing_subtitles` | integer | no | `0` to `9007199254740991` |
| `next_cursor` | string | no | |
| `offset` | integer | yes | `0` to `999999999999999` |
| `prev_cursor` | string | no | |
| `total` | integer | yes | `0` to `999999999999999` |

### Shape `RootSort`

Type\: one of `"title"`, `"-title"`, `"missing"`, `"-missing"`, `"first_shown"`, `"-first_shown"`

### Shape `RoundDoc`

An answer may carry members not listed here; a client ignores them.

Members of RoundDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `asked` | integer | yes | `0` to `9007199254740991` |
| `began` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `dropped` | integer | yes | `0` to `9007199254740991` |
| `found` | integer | yes | `0` to `9007199254740991` |
| `id` | integer | yes | `0` to `9007199254740991` |
| `last` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `later` | integer | yes | `0` to `9007199254740991` |
| `left` | integer | yes | `0` to `9007199254740991` |
| `refused` | integer | yes | `0` to `9007199254740991` |
| `runs` | boolean | yes | |
| `searched` | integer | yes | `0` to `9007199254740991` |
| `source` | string | yes | |
| `unsaved` | integer | yes | `0` to `9007199254740991` |

### Shape `Rule`

An answer may carry members not listed here; a client ignores them.

Members of Rule

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `audio` | string | yes | |
| `targets` | array of [`Wanted`](#shape-wanted) or null | yes | |

### Shape `RuleInput`

A member not listed here is refused.

Members of RuleInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `audio` | string | yes | |
| `targets` | array of [`WantedInput`](#shape-wantedinput) or null | yes | |

### Shape `Save_BackupSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_BackupSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`BackupSettingsInput`](#shape-backupsettingsinput) | yes | |

### Shape `Save_CleanUpSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_CleanUpSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`CleanUpSettingsInput`](#shape-cleanupsettingsinput) | yes | |

### Shape `Save_EmbeddedSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_EmbeddedSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`EmbeddedSettingsInput`](#shape-embeddedsettingsinput) | yes | |

### Shape `Save_GeneralSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_GeneralSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`GeneralSettingsInput`](#shape-generalsettingsinput) | yes | |

### Shape `Save_LanguageSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_LanguageSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`LanguageSettingsInput`](#shape-languagesettingsinput) | yes | |

### Shape `Save_LogSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_LogSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`LogSettingsInput`](#shape-logsettingsinput) | yes | |

### Shape `Save_MetadataSettings_TokenSecret`

A member not listed here is refused.

Members of Save\_MetadataSettings\_TokenSecret

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`TokenSecret`](#shape-tokensecret) | no | |
| `value` | [`MetadataSettingsInput`](#shape-metadatasettingsinput) | yes | |

### Shape `Save_ReachSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_ReachSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`ReachSettingsInput`](#shape-reachsettingsinput) | yes | |

### Shape `Save_ScanSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_ScanSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`ScanSettingsInput`](#shape-scansettingsinput) | yes | |

### Shape `Save_SearchSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_SearchSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`SearchSettingsInput`](#shape-searchsettingsinput) | yes | |

### Shape `Save_SignInSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_SignInSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`SignInSettingsInput`](#shape-signinsettingsinput) | yes | |

### Shape `Save_SingleSignOnSettings_ClientSecret`

A member not listed here is refused.

Members of Save\_SingleSignOnSettings\_ClientSecret

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`ClientSecret`](#shape-clientsecret) | no | |
| `value` | [`SingleSignOnSettingsInput`](#shape-singlesignonsettingsinput) | yes | |

### Shape `Save_SiteSettings_SiteSecrets`

A member not listed here is refused.

Members of Save\_SiteSettings\_SiteSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`SiteSecrets`](#shape-sitesecrets) | no | |
| `value` | [`SiteSettingsInput`](#shape-sitesettingsinput) | yes | |

### Shape `Save_TimingSettings_NoSecrets`

A member not listed here is refused.

Members of Save\_TimingSettings\_NoSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `clear` | array of string or null | no | |
| `secrets` | [`NoSecrets`](#shape-nosecrets) | no | |
| `value` | [`TimingSettingsInput`](#shape-timingsettingsinput) | yes | |

### Shape `Saved`

An answer may carry members not listed here; a client ignores them.

Members of Saved

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `by` | string | yes | |

### Shape `ScanSettings`

An answer may carry members not listed here; a client ignores them.

Members of ScanSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `change_interval_ms` | integer | yes | `10000` to `3600000` |
| `hour` | integer or null | yes | `0` to `23` |
| `new_at_hour` | boolean | yes | |
| `whole_interval_ms` | integer | yes | `3600000` to `2592000000` |

### Shape `ScanSettingsInput`

A member not listed here is refused.

Members of ScanSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `change_interval_ms` | integer | yes | `10000` to `3600000` |
| `hour` | integer or null | yes | `0` to `23` |
| `new_at_hour` | boolean | yes | |
| `whole_interval_ms` | integer | yes | `3600000` to `2592000000` |

### Shape `SearchSettings`

An answer may carry members not listed here; a client ignores them.

Members of SearchSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `longest_wait_days` | integer | yes | `1` to `365` |
| `min_fit` | [`Fit`](#shape-fit) | yes | |
| `min_fit_by_target` | map of string to [`Fit`](#shape-fit) or null | yes | |
| `scan_delay_ms` | integer | yes | `5000` to `600000` |
| `upgrade_window_days` | integer | yes | `0` to `365` |
| `upgrades` | boolean | yes | |

### Shape `SearchSettingsInput`

A member not listed here is refused.

Members of SearchSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `longest_wait_days` | integer | yes | `1` to `365` |
| `min_fit` | [`Fit`](#shape-fit) | yes | |
| `min_fit_by_target` | map of string to [`Fit`](#shape-fit) or null | yes | |
| `scan_delay_ms` | integer | yes | `5000` to `600000` |
| `upgrade_window_days` | integer | yes | `0` to `365` |
| `upgrades` | boolean | yes | |

### Shape `SearchesDoc`

An answer may carry members not listed here; a client ignores them.

Members of SearchesDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `left` | integer | yes | `0` to `9007199254740991` |
| `next` | array of [`WaitingDoc`](#shape-waitingdoc) or null | yes | |
| `now` | array of [`SearchingDoc`](#shape-searchingdoc) or null | yes | |
| `paused_since` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `rounds` | array of [`RoundDoc`](#shape-rounddoc) or null | yes | |

### Shape `SearchingDoc`

An answer may carry members not listed here; a client ignores them.

Members of SearchingDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `by_person` | boolean | yes | |
| `instance` | string | yes | |
| `item` | string | yes | |
| `since` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `sites` | array of [`SiteAskedDoc`](#shape-siteaskeddoc) or null | yes | |
| `title` | string | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `SecretState`

Type\: one of `"not_set"`, `"usable"`, `"again"`

### Shape `SectionEffect`

An answer may carry members not listed here; a client ignores them.

Members of SectionEffect

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `effect` | [`Effect`](#shape-effect) | yes | |
| `fields` | array of string or null | yes | |

### Shape `SectionLoss`

An answer may carry members not listed here; a client ignores them.

Members of SectionLoss

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `count` | integer | yes | `-2147483648` to `2147483647` |
| `field` | string | yes | |
| `oldest_at` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `SectionState`

An answer may carry members not listed here; a client ignores them.

Members of SectionState

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `deletes` | array of [`SectionLoss`](#shape-sectionloss) | no | |
| `effects` | array of [`SectionEffect`](#shape-sectioneffect) or null | yes | |
| `invalid` | boolean | yes | |
| `name` | string | yes | |
| `offered` | boolean | yes | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secret_missing` | boolean | yes | |
| `title` | string | yes | |

### Shape `Sections`

An answer may carry members not listed here; a client ignores them.

Members of Sections

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `confirmed` | boolean | no | |
| `missing` | array of array of string or null or null | yes | |
| `sections` | array of [`SectionState`](#shape-sectionstate) or null | yes | |
| `tag` | string | no | |
| `waits` | array of [`Effect`](#shape-effect) | no | |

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

### Shape `ServerAddRequest`

A member not listed here is refused.

Members of ServerAddRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | yes | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `id` | string | yes | `1` to `32` bytes |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `type` | [`ServerType`](#shape-servertype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `ServerLabelsDoc`

An answer may carry members not listed here; a client ignores them.

Members of ServerLabelsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `error` | string | no | |
| `labels` | array of [`LabelDoc`](#shape-labeldoc) or null | yes | |
| `not_held` | boolean | no | |
| `server` | string | yes | |

### Shape `ServerSaveRequest`

A member not listed here is refused.

Members of ServerSaveRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `type` | [`ServerType`](#shape-servertype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `ServerSettingsDoc`

An answer may carry members not listed here; a client ignores them.

Members of ServerSettingsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | [`KeyState`](#shape-keystate) | yes | |
| `enabled` | boolean | yes | |
| `id` | string | yes | `1` to `32` bytes |
| `path_mappings` | array of [`PathMappingDoc`](#shape-pathmappingdoc) or null | yes | `0` to `32` items |
| `tag` | string | yes | |
| `type` | [`ServerType`](#shape-servertype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `ServerTestRequest`

A member not listed here is refused.

Members of ServerTestRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `id` | string | no | `1` to `32` bytes |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `type` | [`ServerType`](#shape-servertype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `ServerType`

Type\: one of `"jellyfin"`, `"plex"`

### Shape `SettingsOf`

A member not listed here is refused.

Members of SettingsOf

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `agreed` | array of string or null | no | |
| `run` | string | yes | `1` to `255` bytes |

### Shape `SignInSettings`

An answer may carry members not listed here; a client ignores them.

Members of SignInSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `check_breached_passwords` | boolean | yes | |
| `idle_ms` | integer | yes | `300000` to `86400000` |
| `trusted_idle_ms` | integer | yes | `3600000` to `7776000000` |

### Shape `SignInSettingsInput`

A member not listed here is refused.

Members of SignInSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `check_breached_passwords` | boolean | yes | |
| `idle_ms` | integer | yes | `300000` to `86400000` |
| `trusted_idle_ms` | integer | yes | `3600000` to `7776000000` |

### Shape `SingleSignOnSettings`

An answer may carry members not listed here; a client ignores them.

Members of SingleSignOnSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `allowed_groups` | array of string or null | yes | |
| `ask_hourly` | boolean | yes | |
| `auto_provision` | boolean | yes | |
| `client_id` | string | yes | |
| `enabled` | boolean | yes | |
| `issuer` | string | yes | |
| `provider_name` | string | yes | |

### Shape `SingleSignOnSettingsInput`

A member not listed here is refused.

Members of SingleSignOnSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `allowed_groups` | array of string or null | yes | |
| `ask_hourly` | boolean | yes | |
| `auto_provision` | boolean | yes | |
| `client_id` | string | yes | |
| `enabled` | boolean | yes | |
| `issuer` | string | yes | |
| `provider_name` | string | yes | |

### Shape `SiteAnswerDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteAnswerDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `answer` | [`ProviderAnswer`](#shape-provideranswer) | yes | |
| `cause` | string | no | |
| `count` | integer | no | `0` to `9007199254740991` |
| `credit` | [`CreditDoc`](#shape-creditdoc) | no | |
| `more` | boolean | no | |
| `site` | string | yes | |
| `until` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `SiteAskedDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteAskedDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `site` | string | yes | |
| `state` | [`AskState`](#shape-askstate) | yes | |

### Shape `SiteDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `complete` | boolean | yes | |
| `condition` | [`Condition`](#shape-condition) or null | yes | |
| `credit_text` | string | no | |
| `credit_url` | string | no | |
| `downloads` | [`SiteDownloadsDoc`](#shape-sitedownloadsdoc) | no | |
| `enabled` | boolean | yes | |
| `has_options` | boolean | yes | |
| `id` | string | yes | `1` to `32` bytes |
| `login` | [`SiteLogin`](#shape-sitelogin) | yes | |
| `priority` | integer | yes | `0` to `9007199254740991` |
| `summary` | string | yes | |

### Shape `SiteDownloadsDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteDownloadsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `left` | integer | yes | `0` to `9007199254740991` |
| `of` | integer | yes | `0` to `9007199254740991` |
| `until` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `SiteHealthDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteHealthDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `health` | [`ProviderHealth`](#shape-providerhealth) | yes | |
| `id` | string | yes | |
| `reason` | string | no | |
| `until` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

### Shape `SiteLogin`

Type\: one of `"none"`, `"api_key"`, `"username_and_api_key"`, `"username_password_and_api_key"`

### Shape `SiteSecrets`

A member not listed here is refused.

Members of SiteSecrets

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `password` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |

### Shape `SiteSettings`

An answer may carry members not listed here; a client ignores them.

Members of SiteSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `enabled` | boolean | yes | |
| `languages` | array of string or null | yes | |
| `options` | [`Options`](#shape-options) | yes | |
| `priority` | integer | yes | `0` to `100` |
| `username` | string | yes | |

### Shape `SiteSettingsInput`

A member not listed here is refused.

Members of SiteSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `enabled` | boolean | yes | |
| `languages` | array of string or null | yes | |
| `options` | [`OptionsInput`](#shape-optionsinput) | yes | |
| `priority` | integer | yes | `0` to `100` |
| `username` | string | yes | |

### Shape `SiteTallyDoc`

An answer may carry members not listed here; a client ignores them.

Members of SiteTallyDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `added` | integer | yes | `0` to `9007199254740991` |
| `refused` | integer | yes | `0` to `9007199254740991` |
| `replaced` | integer | yes | `0` to `9007199254740991` |
| `retimed` | integer | yes | `0` to `9007199254740991` |
| `site` | string | no | |

### Shape `SourceAddRequest`

A member not listed here is refused.

Members of SourceAddRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | yes | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `exclude_tags` | array of string | no | `0` to `32` items |
| `id` | string | yes | |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `public_url` | string | no | at most `2048` bytes |
| `type` | [`SourceType`](#shape-sourcetype) | yes | |
| `url` | string | yes | at most `2048` bytes |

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
| `enabled` | boolean | yes | |
| `events` | boolean | yes | |
| `held` | array of string or null | yes | |
| `held_count` | integer | yes | `0` to `9007199254740991` |
| `id` | string | yes | |
| `kinds` | array of [`SourceKindDoc`](#shape-sourcekinddoc) or null | yes | |
| `next_scan_at` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `probed` | boolean | yes | |
| `tags` | boolean | yes | |
| `type` | [`SourceType`](#shape-sourcetype) | yes | |

### Shape `SourceKindDoc`

An answer may carry members not listed here; a client ignores them.

Members of SourceKindDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `changes` | boolean | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `posters` | boolean | yes | |
| `rescan` | boolean | yes | |

### Shape `SourceSaveRequest`

A member not listed here is refused.

Members of SourceSaveRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `exclude_tags` | array of string | no | `0` to `32` items |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `public_url` | string | no | at most `2048` bytes |
| `type` | [`SourceType`](#shape-sourcetype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `SourceSettingsDoc`

An answer may carry members not listed here; a client ignores them.

Members of SourceSettingsDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | [`KeyState`](#shape-keystate) | yes | |
| `enabled` | boolean | yes | |
| `exclude_tags` | array of string or null | no | `0` to `32` items |
| `id` | string | yes | |
| `only_here` | integer | yes | `0` to `9007199254740991` |
| `path_mappings` | array of [`PathMappingDoc`](#shape-pathmappingdoc) or null | yes | `0` to `32` items |
| `public_url` | string | no | at most `2048` bytes |
| `read_whole_at` | string | no | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `tag` | string | yes | |
| `type` | [`SourceType`](#shape-sourcetype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `SourceTestRequest`

A member not listed here is refused.

Members of SourceTestRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `api_key` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |
| `enabled` | boolean | yes | |
| `exclude_tags` | array of string | no | `0` to `32` items |
| `id` | string | no | |
| `path_mappings` | array of [`PathMappingDocInput`](#shape-pathmappingdocinput) or null | yes | `0` to `32` items |
| `public_url` | string | no | at most `2048` bytes |
| `type` | [`SourceType`](#shape-sourcetype) | yes | |
| `url` | string | yes | at most `2048` bytes |

### Shape `SourceType`

Type\: one of `"radarr"`, `"sonarr"`

### Shape `SpeechDoc`

An answer may carry members not listed here; a client ignores them.

Members of SpeechDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `spans` | array of [`SpokenDoc`](#shape-spokendoc) or null | yes | |

### Shape `SpokenDoc`

An answer may carry members not listed here; a client ignores them.

Members of SpokenDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `end_ms` | integer | yes | `0` to `86400000` |
| `start_ms` | integer | yes | `0` to `86400000` |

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
| `seq` | integer | yes | `0` to `9007199254740991` |
| `sites` | array of [`SiteHealthDoc`](#shape-sitehealthdoc) or null | yes | |
| `time_zone` | string | no | |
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

### Shape `TagRule`

An answer may carry members not listed here; a client ignores them.

Members of TagRule

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `label` | string | yes | |
| `targets` | array of [`Wanted`](#shape-wanted) or null | yes | |

### Shape `TagRuleInput`

A member not listed here is refused.

Members of TagRuleInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `label` | string | yes | |
| `targets` | array of [`WantedInput`](#shape-wantedinput) or null | yes | |

### Shape `TargetDoc`

An answer may carry members not listed here; a client ignores them.

Members of TargetDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `name` | string | yes | |
| `tag` | string | yes | |
| `variants` | array of [`SubtitleVariant`](#shape-subtitlevariant) or null | yes | |

### Shape `TestDoc`

An answer may carry members not listed here; a client ignores them.

Members of TestDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `message` | string | no | |
| `ok` | boolean | yes | |
| `reason` | [`TestReason`](#shape-testreason) | no | |

### Shape `TestReason`

Type\: one of `"unreachable"`, `"unauthorized"`, `"not_found"`, `"unusable_answer"`, `"unsupported"`, `"folders_do_not_match"`, `"key_unusable"`, `"login_incomplete"`, `"asked_too_often"`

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

### Shape `TimingSettings`

An answer may carry members not listed here; a client ignores them.

Members of TimingSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `audio_fallback` | boolean | yes | |
| `sync` | boolean | yes | |

### Shape `TimingSettingsInput`

A member not listed here is refused.

Members of TimingSettingsInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `audio_fallback` | boolean | yes | |
| `sync` | boolean | yes | |

### Shape `TimingSkip`

Type\: one of `"none"`, `"hash"`, `"same_release"`, `"forced"`, `"disabled"`

### Shape `TimingVerdict`

Type\: one of `"trusted"`, `"verified"`, `"unverified"`, `"different_cut"`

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

### Shape `TitleLanguagesRequest`

A member not listed here is refused.

Members of TitleLanguagesRequest

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `languages` | array of [`WantedInput`](#shape-wantedinput) or null | yes | |

### Shape `TokenSecret`

A member not listed here is refused.

Members of TokenSecret

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `tmdb_token` | string | no | at most `4096` bytes; a secret, sent and never answered; format `"password"` |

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

### Shape `TryResult`

Type\: one of `"delivered"`, `"refused"`, `"added"`, `"replaced"`, `"retimed"`

### Shape `UnclearDoc`

An answer may carry members not listed here; a client ignores them.

Members of UnclearDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `could_be` | array of string or null | yes | |
| `file` | [`FileDoc`](#shape-filedoc) | yes | |

### Shape `UnidentifiedDoc`

An answer may carry members not listed here; a client ignores them.

Members of UnidentifiedDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `item_title` | string | yes | |
| `kind` | [`MediaKind`](#shape-mediakind) | yes | |
| `link` | string | no | |
| `numbering` | [`NumberingDoc`](#shape-numberingdoc) | no | |
| `others` | array of [`ClaimantDoc`](#shape-claimantdoc) or null | yes | |
| `reason` | [`UnidentifiedReason`](#shape-unidentifiedreason) | yes | |
| `source` | string | yes | |
| `title` | string | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `UnidentifiedReason`

Type\: one of `"none"`, `"no_id"`, `"scheme_unknown"`, `"no_number"`, `"order_unknown"`, `"not_in_catalogue"`, `"conflict"`, `"duplicate"`, `"sources_disagree"`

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

### Shape `View_BackupSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_BackupSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`BackupSettings`](#shape-backupsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`BackupSettings`](#shape-backupsettings) | yes | |

### Shape `View_CleanUpSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_CleanUpSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`CleanUpSettings`](#shape-cleanupsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`CleanUpSettings`](#shape-cleanupsettings) | yes | |

### Shape `View_EmbeddedSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_EmbeddedSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`EmbeddedSettings`](#shape-embeddedsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`EmbeddedSettings`](#shape-embeddedsettings) | yes | |

### Shape `View_GeneralSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_GeneralSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`GeneralSettings`](#shape-generalsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`GeneralSettings`](#shape-generalsettings) | yes | |

### Shape `View_LanguageSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_LanguageSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`LanguageSettings`](#shape-languagesettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`LanguageSettings`](#shape-languagesettings) | yes | |

### Shape `View_LogSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_LogSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`LogSettings`](#shape-logsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`LogSettings`](#shape-logsettings) | yes | |

### Shape `View_MetadataSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_MetadataSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`MetadataSettings`](#shape-metadatasettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`MetadataSettings`](#shape-metadatasettings) | yes | |

### Shape `View_ReachSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_ReachSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`ReachSettings`](#shape-reachsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`ReachSettings`](#shape-reachsettings) | yes | |

### Shape `View_ScanSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_ScanSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`ScanSettings`](#shape-scansettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`ScanSettings`](#shape-scansettings) | yes | |

### Shape `View_SearchSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_SearchSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`SearchSettings`](#shape-searchsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`SearchSettings`](#shape-searchsettings) | yes | |

### Shape `View_SignInSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_SignInSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`SignInSettings`](#shape-signinsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`SignInSettings`](#shape-signinsettings) | yes | |

### Shape `View_SingleSignOnSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_SingleSignOnSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`SingleSignOnSettings`](#shape-singlesignonsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`SingleSignOnSettings`](#shape-singlesignonsettings) | yes | |

### Shape `View_SiteSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_SiteSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`SiteSettings`](#shape-sitesettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`SiteSettings`](#shape-sitesettings) | yes | |

### Shape `View_TimingSettings`

An answer may carry members not listed here; a client ignores them.

Members of View\_TimingSettings

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `invalid` | array of [`Fault`](#shape-fault) | no | |
| `offered` | [`TimingSettings`](#shape-timingsettings) | no | |
| `saved` | [`Saved`](#shape-saved) | no | |
| `secrets` | map of string to [`SecretState`](#shape-secretstate) or null | yes | |
| `tag` | string | yes | |
| `value` | [`TimingSettings`](#shape-timingsettings) | yes | |

### Shape `WaitDoc`

An answer may carry members not listed here; a client ignores them.

Members of WaitDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `next_at` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |
| `site` | string | yes | `1` to `32` bytes |
| `target` | string | yes | |
| `times` | integer | yes | `0` to `9007199254740991` |

### Shape `WaitingDoc`

An answer may carry members not listed here; a client ignores them.

Members of WaitingDoc

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `by_person` | boolean | yes | |
| `instance` | string | yes | |
| `item` | string | yes | |
| `title` | string | yes | |
| `year` | integer | no | `0` to `9007199254740991` |

### Shape `Wanted`

An answer may carry members not listed here; a client ignores them.

Members of Wanted

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `hi_counts` | boolean | yes | |
| `tag` | string | yes | |
| `variants` | array of [`SubtitleVariant`](#shape-subtitlevariant) or null | yes | |

### Shape `WantedBy`

Type\: one of `"title"`, `"tag"`, `"audio"`, `"default"`

### Shape `WantedInput`

A member not listed here is refused.

Members of WantedInput

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `hi_counts` | boolean | yes | |
| `tag` | string | yes | |
| `variants` | array of [`SubtitleVariant`](#shape-subtitlevariant) or null | yes | |

### Shape `WhyNot`

Type\: one of `"none"`, `"no_candidate"`, `"below_min_fit"`, `"different_cut"`, `"pre_release"`, `"language_manual_only"`, `"partial_coverage"`, `"format_unsupported"`, `"identity_unconfirmed"`, `"different_episode"`, `"episode_count"`, `"order_undetermined"`, `"file_undetermined"`, `"reference_unread"`, `"never_again"`

### Shape `Withdraw`

A member not listed here is refused.

Members of Withdraw

| Member | Type | Required | Constraints |
| --- | --- | --- | --- |
| `asked` | string | yes | at most `35` characters; pattern `"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\\.[0-9]{1,9})?(?:Z\|[+-][0-9]{2}:[0-9]{2})$"`; format `"date-time"` |

Generated by wiregen from the OpenAPI document of version `1.0`.
