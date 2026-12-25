#!/usr/bin/env bash
# subflux beside a real Plex and a real Jellyfin, which are thrown away afterwards.
# The films and the series are invented; each server scans them once. Then subflux
# saves a subtitle beside a film and one beside an episode, and both servers have
# to show them without another scan. Needs Docker, ffmpeg, jq, Go; run it on a
# machine that is thrown away too.
# shellcheck disable=SC2329 # some functions are called by the trap and by within
set -euo pipefail
cd "$(dirname "$0")/../.."
plexImage=docker.io/plexinc/pms-docker:1.43.6.11212-fa660d0cd@sha256:78be67b5a53da4ca21c9c78614486b9e54a39715f2c4eb558b451c7ff49e02ff
jellyfinImage=docker.io/jellyfin/jellyfin:12.4@sha256:fea863d0cd9ec445985d9c75fc6ed64e38a1d2766cf0c250a33d553f4fc1b771
D=$(mktemp -d)
mkdir "$D/data" "$D/films" "$D/plex" "$D/jellyfin"
failed=0
app=
inv=
want() { if [ "$2" = "$3" ]; then printf 'ok    %-52s %s\n' "$1" "$2"; else
  printf 'WRONG %-52s %s, want %s\n' "$1" "$2" "$3"
  failed=1
fi; }
ending() {
  [ $? = 0 ] && [ "$failed" = 0 ] || {
    tail -20 "$D/app.log"
    docker logs jellyfin 2>&1 | grep -E "\[(WRN|ERR)\]" | tail -15
    docker logs plex 2>&1 | tail -15
  }
  kill "$app" "$inv" 2>/dev/null || true
  docker rm -f plex jellyfin >/dev/null 2>&1 || true
}
trap ending EXIT
# within waits up to so many seconds until a command says a word.
within() {
  local got=
  for _ in $(seq "$1"); do
    got=$("${@:3}" 2>/dev/null) || true
    [ "$got" = "$2" ] && break
    sleep 1
  done
  echo "$got"
}

go build -o "$D/subflux" ./cmd/subflux
go build -o "$D/invented" ./cmd/invented
"$D/invented" -listen 127.0.0.1:27979 -media "$D/films" -films 2 >"$D/invented.log" 2>&1 &
inv=$!
made() { find "$D/films" -name '*.mkv' | wc -l; }
want "two films and three files of a series are there" "$(within 60 5 made)" 5
sudo chmod -R a+rX "$D"

docker run -d --name plex -p 127.0.0.1:32400:32400 -e ALLOWED_NETWORKS=172.16.0.0/12,127.0.0.0/8 -v "$D/films:/data/films:ro" "$plexImage" >/dev/null
docker run -d --name jellyfin -p 127.0.0.1:8096:8096 -v "$D/films:/media/films:ro" "$jellyfinImage" >/dev/null

token=$(openssl rand -hex 10)
plex() { # method path
  curl -sS --fail-with-body -X "$1" -H "X-Plex-Token: $token" -H 'Accept: application/json' "http://127.0.0.1:32400$2"
}
plexUp() { plex GET /library/sections | jq '.MediaContainer.size'; }
want "Plex runs" "$(within 180 0 plexUp)" 0
plex POST "/library/sections?name=Films&type=movie&agent=tv.plex.agents.none&scanner=Plex%20Movie&language=xn&location=%2Fdata%2Ffilms" >/dev/null
plex POST "/library/sections?name=Series&type=show&agent=tv.plex.agents.none&scanner=Plex%20TV%20Series&language=xn&location=%2Fdata%2Ffilms%2FThe%20Salt%20Road" >/dev/null || true

auth='MediaBrowser Client="trial", Device="trial", DeviceId="trial", Version="1"'
jelly() { # method path [body]
  curl -sS --fail-with-body -X "$1" -H "Authorization: $auth" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://127.0.0.1:8096$2"
}
jellyUp() { jelly GET /System/Info/Public | jq -r .ProductName; }
want "Jellyfin runs" "$(within 180 'Jellyfin Server' jellyUp)" "Jellyfin Server"
jelly POST /Startup/Configuration '{"UICulture":"en-US","MetadataCountryCode":"US","PreferredMetadataLanguage":"en"}' >/dev/null
within 30 ok sh -c 'curl -sf http://127.0.0.1:8096/Startup/User >/dev/null && echo ok' >/dev/null
jelly POST /Startup/User '{"Name":"ann","Password":"a phrase"}' >/dev/null
jelly POST /Startup/Complete >/dev/null
auth="$auth, Token=\"$(jelly POST /Users/AuthenticateByName '{"Username":"ann","Pw":"a phrase"}' | jq -r .AccessToken)\""
jelly POST '/Auth/Keys?app=subflux' >/dev/null
key=$(jelly GET /Auth/Keys | jq -r '.Items[]|select(.AppName=="subflux").AccessToken')
library() { # name type folder
  jelly POST "/Library/VirtualFolders?name=$1&collectionType=$2&refreshLibrary=true" \
    "{\"LibraryOptions\":{\"Enabled\":true,\"EnableRealtimeMonitor\":false,\"EnableInternetProviders\":false,\"PathInfos\":[{\"Path\":\"$3\"}]}}" >/dev/null
}
library Films movies /media/films
library Series tvshows "/media/films/The Salt Road"

# What each server says of the subtitles beside a file: the languages.
plexSays() { # section type file
  local id
  id=$(plex GET "/library/sections/$1/all?type=$2" | jq -r --arg f "$3" '[.MediaContainer.Metadata[]?|select(.Media[].Part[].file|endswith($f))][0].ratingKey')
  plex GET "/library/metadata/$id" | jq -c '[.MediaContainer.Metadata[0].Media[0].Part[0].Stream[]|select(.streamType==3 and .key!=null)|.languageTag]'
}
jellySays() { # file
  jelly GET '/Items?Recursive=true&IncludeItemTypes=Movie,Episode&Fields=Path,MediaSources,MediaStreams' \
    | jq -c --arg f "$1" '[.Items[]|select(.Path|endswith($f))][0]|[.MediaStreams[]|select(.Type=="Subtitle" and .IsExternal)|.Language]'
}
film="The Lantern Keeper (1981).mkv"
episode="The Salt Road - S01E03E04.mkv"
want "Plex found the film, without a subtitle" "$(within 120 '[]' plexSays 1 1 "$film")" '[]'
want "Plex found the episodes" "$(within 120 '[]' plexSays 2 4 "$episode")" '[]'
want "Jellyfin found the film" "$(within 120 '[]' jellySays "$film")" '[]'
want "Jellyfin found the episodes" "$(within 120 '[]' jellySays "$episode")" '[]'

"$D/subflux" -data "$D/data" -shift 20000 >"$D/app.log" 2>&1 &
app=$!
c() { "$D/subflux" -data "$D/data" call "$@" 2>/dev/null; }
healthy() { "$D/subflux" -ops 127.0.0.1:28375 health && echo well; }
want "subflux runs" "$(within 30 well healthy)" well
save() { c "settings.save_$1" -; }
save folders <<<"{\"If-Match\":\"\\\"default\\\"\",\"media\":[\"$D/films\"]}" >/dev/null
save languages <<<'{"If-Match":"\"default\"","wanted":[{"language":"fr","kinds":["plain"]}],"rules":[],"close_forms":false,"ignored":["pgs"]}' >/dev/null
from() { echo "{\"id\":\"$1\",\"kind\":\"$1\",\"url\":\"http://127.0.0.1:27979\",\"key\":{\"value\":\"invented\"},\"paths\":[{\"there\":\"/movies\",\"here\":\"$D/films\"}],\"leave_out\":[]}"; }
save sources <<<"{\"If-Match\":\"\\\"default\\\"\",\"sources\":[$(from radarr),$(from sonarr)]}" >/dev/null
server() { echo "{\"id\":\"$1\",\"kind\":\"$1\",\"url\":\"$2\",\"key\":{\"value\":\"$3\"},\"paths\":[{\"there\":\"$4\",\"here\":\"$D/films\"}]}"; }
want "both servers are taken" "$(save servers <<<"{\"If-Match\":\"\\\"default\\\"\",\"servers\":[$(server plex http://127.0.0.1:32400 "$token" /data/films),$(server jellyfin http://127.0.0.1:8096 "$key" /media/films)]}" | jq -c '[.value.servers[].id]')" '["plex","jellyfin"]'
known() { c titles.list '{}' | jq -c '[.total,.counts.show.unknown]'; }
want "subflux knows all" "$(within 60 '[3,0]' known)" '[3,0]'

upload() { # title file
  local video
  video=$(c titles.get "{\"title\":\"$1\"}" | jq -r --arg f "$2" '.videos[]|select(.path|endswith($f)).id')
  printf '1\n00:00:21,000 --> 00:00:23,000\nBonsoir.\n' >"$D/fr.srt"
  curl -s --unix-socket "$D/data/app.sock" -X POST -H 'Content-Type: application/octet-stream' --data-binary @"$D/fr.srt" \
    "http://localhost/api/titles/$1/videos/$video/subtitles?language=fr&kind=plain" | jq -c '[.name,.code]'
}
upload movie-tmdb-900001 "$film"
upload series-tvdb-990001 "$episode"
begun=$SECONDS
want "Plex shows it at the film" "$(within 90 '["fr"]' plexSays 1 1 "$film")" '["fr"]'
want "and at the episodes" "$(within 60 '["fr"]' plexSays 2 4 "$episode")" '["fr"]'
want "Jellyfin shows it at the film" "$(within 90 '["fra"]' jellySays "$film")" '["fra"]'
want "and at the episodes" "$(within 60 '["fra"]' jellySays "$episode")" '["fra"]'
echo "      after $((SECONDS - begun)) seconds"
want "no problem" "$(c problems.list | jq -c '[.items[].code]')" '[]'
want "no key in the log" "$(grep -c -e "$key" -e "$token" "$D/app.log" || true)" 0
exit $failed
