-- The library as the sources list it: kept, in every backup.
create table sources(
  id          text primary key not null,
  kind        text not null,
  url         text not null,
  public_url  text not null,
  enabled     integer not null check(enabled in (0, 1)),
  paths       text not null check(json_valid(paths)),
  exclude_tags text check(json_valid(exclude_tags)),  -- null: nobody has chosen any
  api_key     text,                         -- sealed; null: it has to be given again
  key_number  integer not null,             -- the number the key was sealed under
  tag         text not null,                -- new with every save
  tag_from    text not null default '',     -- the tag its newest save started from
  attempt     text not null default '',     -- what tells that save from every other
  number      integer not null,             -- new with every change after which it is read anew
  proof       text,                         -- the install's own id, when it tells one
  pending     integer not null default 0,   -- the connection changed and nobody knows yet whose it is
  cursor      blob,                         -- read up to here; null: the next read is a whole one
  cursor_kinds integer not null default 0,  -- a bit for each media.Kind
  read_whole  integer
) strict, without rowid;

create table media_servers(
  id          text primary key not null,
  kind        text not null,
  url         text not null,
  enabled     integer not null check(enabled in (0, 1)),
  paths       text not null check(json_valid(paths)),
  api_key     text,
  key_number  integer not null,
  tag         text not null,
  tag_from    text not null default '',
  attempt     text not null default ''
) strict, without rowid;

-- One counter for both, which never gives a number twice.
create table connection_numbers(
  only integer primary key not null check(only = 1),
  last integer not null
) strict;
insert into connection_numbers (only, last) values (1, 0);

create table titles(
  id         integer primary key autoincrement,
  source     text not null references sources(id) on delete cascade,
  kind       integer not null check(kind in (1, 2)),  -- media.Kind: 1 a series, 2 a film
  native     text not null,
  name       text,                          -- the public name; null: not placed
  name_last  text,                          -- it, or while it has none the last one it had
  name_since integer,                       -- since when it has name_last
  reason     integer not null default 0,    -- why it is not placed
  title      text not null,
  sorted     text not null,                 -- it as titlenorm spells it
  search     text not null,                 -- it and its other titles as textfold writes them, one on each line
  year       integer not null default 0,
  shown      text not null default '0000',  -- the day it was first shown, or its year: both compare as text
  scheme     integer not null default 0,
  tvdb       integer not null default 0,
  tmdb       integer not null default 0,
  imdb       integer not null default 0,
  spoken     text not null default '',
  excluded   integer not null default 0,
  facts      text not null check(json_valid(facts)),  -- order, link, other titles, outcome
  digest     blob not null,                 -- of the whole report
  read_at    integer not null,
  other_install integer not null default 0, -- read from an install the source no longer is, so its numbers for files say nothing
  unique(source, kind, native)
) strict;
create index titles_name on titles(name) where name is not null;
create index titles_last on titles(name_last) where name_last is not null;

create table videos(
  id      integer primary key autoincrement,
  path    text not null unique,
  handle  text not null unique,             -- a short digest of the path, its name in the calls
  release text not null default ''
) strict;

create table entries(
  id          integer primary key autoincrement,
  title       integer not null references titles(id) on delete cascade,
  native      text not null,
  file        text not null default '',     -- the source's number for the file
  season      integer not null default -1,  -- under the public name; -1, -1 for a film, and while nobody knows it
  episode     integer not null default -1,
  last_season  integer not null default -1, -- the last ones it had, where what was made for it waits
  last_episode integer not null default -1,
  own_season  integer not null default -1,  -- as the source shows it
  own_episode integer not null default -1,
  absolute    integer not null default 0,
  own_id      integer not null default 0,   -- the episode's own id in the title's scheme
  reason      integer not null default 0,
  name        text not null default '',
  aired       text not null default '',
  original    text not null default '',     -- the language it was made in
  spoken      text not null default '',     -- its sound tracks
  excluded    integer not null default 0,
  waits       integer not null default 0,   -- 1: the source shows it otherwise than when it was placed, and nobody can read the title's order now
  video       integer references videos(id),
  facts       text not null check(json_valid(facts)),
  unique(title, native, file)
) strict;
create index entries_video on entries(video) where video is not null;
create index entries_place on entries(title, season, episode);

-- The videos whose subtitles have changed and at which a media server has not looked since:
-- in no backup.
create table untold(
  id     integer primary key autoincrement, -- new with every change, so what is told meanwhile is not taken for it
  server text not null references media_servers(id) on delete cascade,
  video  integer not null references videos(id) on delete cascade,
  unique(server, video)
) strict;
create index untold_next on untold(server, id);
create index untold_video on untold(video);

-- Seen on a disk or asked of a catalogue again: may be emptied, in no backup.
create table looks(
  video     integer primary key not null references videos(id) on delete cascade,
  size      integer,
  modified  integer,
  folder_at integer,                        -- when the folder beside it was read
  tracks    text check(tracks is null or json_valid(tracks)),
  fps       real,
  length_ms integer not null default 0,     -- 0: it does not say
  speechless integer not null default 0,    -- every sound track says that nobody speaks
  probed_size integer,
  probed_modified integer,
  probed_at integer,
  failed    integer not null default 0
) strict;

create table beside(
  video    integer not null references videos(id) on delete cascade,
  name     text not null,
  language text not null,
  flags    integer not null,
  size     integer not null,
  modified integer not null,
  sum      blob,
  primary key(video, name)
) strict, without rowid;

create table orders(
  title   integer primary key not null references titles(id) on delete cascade,
  reading blob not null,
  held    blob,
  fetched integer not null
) strict;

create table missing(
  name    text not null,
  target  text not null,
  variant integer not null,
  counted integer not null,                 -- of its files; exact, close and lacking make them up
  exact   integer not null,
  close   integer not null,
  lacking integer not null,
  unknown integer not null,                 -- of those lacking: nobody has looked at them yet
  locked  integer not null,
  rules   integer not null,                 -- the generation it was counted under
  primary key(name, target, variant)
) strict, without rowid;

create table refusals(
  video   integer not null references videos(id) on delete cascade,
  target  text not null,
  variant integer not null,
  refusal text not null,                    -- why the last search took nothing
  primary key(video, target, variant)
) strict, without rowid;

-- The searches that one full scan of a source brought into the line. What is counted is
-- a video as it leaves the line: searched, put off for later, or dropped by a person.
create table rounds(
  id       integer primary key autoincrement,
  source   text not null,                   -- it stays when the source goes
  began    integer not null,
  last     integer not null,                -- when the last video left
  searched integer not null default 0,
  later    integer not null default 0,
  dropped  integer not null default 0,
  closed   integer not null default 0,      -- a person has dropped it, so nothing more joins it
  unique(source, began)
) strict;

-- A row while a person has halted the searches that nobody asked for.
create table paused(
  one     integer primary key check(one = 1),
  since   integer not null,
  account integer not null
) strict;

create table queue(
  video      integer primary key not null references videos(id) on delete cascade,
  cause      integer not null,
  place      integer not null,
  not_before integer not null default 0,
  put_off    integer,                       -- when it was first put off
  turn       integer not null default 1,
  round      integer references rounds(id)  -- null for a video that no full scan brought
) strict;
create index queue_round on queue(round) where round is not null;
create index queue_next on queue(cause desc, place);
create index queue_due on queue(not_before);

-- What people made, and what cannot be found again.
create table locks(
  name    text not null,
  season  integer not null,
  episode integer not null,
  target  text not null,
  variant integer not null,
  since   integer not null,
  by      text not null default '',
  primary key(name, season, episode, target, variant)
) strict, without rowid;

-- Subtitles a person never wants again for an episode or film.
create table never_again(
  id        integer primary key autoincrement,
  name      text not null,
  season    integer not null,
  episode   integer not null,
  site      text not null,
  candidate blob not null,                  -- as history has it
  release   text not null default '',
  target    text not null,
  since     integer not null,
  taken_back integer,                       -- when a person took that back: older tries count no more
  unique(name, season, episode, candidate)
) strict;

-- What a person wants for one title in place of the rules.
create table title_languages(
  name      text primary key not null,
  languages text not null check(json_valid(languages)),  -- as the settings have a list; an empty one wants nothing
  since     integer not null
) strict, without rowid;

create table subtitles(
  id        integer primary key autoincrement,
  folder    text not null,
  name      text not null,
  video     text not null,                  -- the path of the video it belongs to
  language  text not null,
  flags     integer not null,
  target    text not null,
  variant   integer not null,
  sum       blob not null,
  size      integer not null,
  modified  integer not null,
  turn      integer not null,               -- the number of the write that made it
  video_size integer not null default 0,    -- of the video it was made for, 0: nobody could read it
  site      text not null default '',
  candidate blob,
  release   text not null default '',
  choice    text not null check(json_valid(choice)),
  timing    blob not null,                  -- timing.AppendTiming
  saved_at  integer not null,
  unique(folder, name)
) strict;
create index subtitles_video on subtitles(video);

create table originals(
  id       integer primary key autoincrement,
  subtitle integer unique references subtitles(id) on delete set null,
  folder   text not null,
  name     text not null,
  saved_at integer not null,
  body     blob not null                    -- timing.AppendCues
) strict;

create table plans(
  id       integer primary key autoincrement,
  folder   text not null,
  name     text not null,
  video    text not null,                   -- follows the video; folder and name do not
  instance integer not null,                -- what the writer called it
  act      integer not null check(act in (1, 2, 3)),  -- save, retime, delete
  sum      blob,                            -- what the file must still hold
  record   text check(record is null or json_valid(record)),
  tries    text not null default '[]' check(json_valid(tries)),
  removes  text not null default '[]' check(json_valid(removes)),
  original blob,                            -- the text before our timing, where it is not kept yet
  made_at  integer not null,
  moved    integer not null default 0,      -- the video was renamed since, so the file is not beside it
  unique(video, name)
) strict;

create table plan_episodes(
  plan    integer not null references plans(id) on delete cascade,
  name    text not null,
  season  integer not null,
  episode integer not null,
  primary key(plan, name, season, episode)
) strict, without rowid;
create index plan_episodes_place on plan_episodes(name, season, episode);

create table history(
  id        integer primary key autoincrement,
  at        integer not null,
  kind      integer not null default 0,     -- media.Kind: 1 of episodes, 2 of a film; 0 of a lock that ended
  site      text not null,
  candidate blob,
  release   text not null default '',
  target    text not null,
  variant   integer not null,
  state     integer not null check(state between 1 and 6),  -- asked, refused, delivered; a lock that ended; delivered in place of another; a time corrected
  refusal   text not null default '',
  by_hand   integer not null default 0,
  path      text not null default '',
  round     integer references rounds(id),
  facts     text not null check(json_valid(facts))
) strict;
create index history_at on history(at, state, site);
create index history_round on history(round, state, refusal) where round is not null;

-- What a filter asks of a try, so that counting reads no whole row.
create index history_shown on history(site, target, state, kind);
create table history_episodes(
  name    text not null,
  season  integer not null,
  episode integer not null,
  try     integer not null references history(id) on delete cascade,
  primary key(name, season, episode, try)
) strict, without rowid;
create index history_episodes_try on history_episodes(try);

create table waits(
  name       text not null,
  season     integer not null,
  episode    integer not null,
  site       text not null,
  target     text not null,
  times      integer not null,
  not_before integer not null,
  primary key(name, season, episode, site, target)
) strict, without rowid;

create table sites(
  site       text primary key not null,
  off_since  integer,
  off_reason text not null default '',
  off_key    text not null default '',      -- fingerprint of the key it was refused for
  used       integer not null default 0,
  used_day   text not null default '',
  paused_until integer
) strict, without rowid;

-- keys that a server refused three times, so that they are not sent any more
create table refused_keys(
  server      text not null,                -- as internal/keygate names it
  fingerprint text not null,
  since       integer not null,
  reason      integer not null,
  status      integer not null,
  primary key(server, fingerprint)
) strict, without rowid;

create table rules(
  only       integer primary key not null check(only = 1),
  digest     blob not null,                 -- of the language rules and the ignored codecs
  generation integer not null,
  counted    integer not null default 0     -- every title is counted under this generation; below 1 not yet, another number each time that has to begin anew
) strict;

-- The work of minutes that people see, and what of it is still to be done.
create table jobs(
  id          text primary key not null,
  owner       integer not null,
  done        integer not null default 0,
  ended       integer,
  rev         integer not null,
  job         text not null check(json_valid(job))
) strict, without rowid;
create index jobs_ended on jobs(done, ended);

-- What a sync of many files has still to do, for the next start of subflux.
create table resync_files(
  job     text not null,
  place   integer not null,
  owner   integer not null,
  audio   integer not null check(audio in (0, 1)),
  video   integer not null,
  name    text not null,
  version text not null,                    -- the file its caller saw
  result  text not null default '',         -- how it ended, '' while it is to be done
  moved   integer not null default 0,       -- by how many ms, and how certain that is
  certain real not null default 0,
  primary key(job, place)
) strict, without rowid;
