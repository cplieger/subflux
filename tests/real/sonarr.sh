#!/usr/bin/env bash
# subflux beside a real Sonarr 5 and a real Sonarr 4, which are thrown away
# afterwards. A file with two episodes is downloaded, renamed and deleted there,
# and each time subflux has to notice it. No subtitle site is asked. Needs Docker,
# ffmpeg, jq, Go and the internet; run it on a machine that is thrown away too.
# shellcheck disable=SC2329 # some functions are called by the trap and by within
set -euo pipefail
cd "$(dirname "$0")/../.."
sonarr5=ghcr.io/hotio/sonarr:nightly-5.0.0.3041@sha256:d095bb8069e4822b531d301975f17cfaf2354f51b6fd8175b363dea8fe063e67
sonarr4=ghcr.io/hotio/sonarr:release-4.0.20.3014@sha256:897fc0a09c9949438d2763d9ee43ea40b052533f1d515a84101c91e75ed2dd04
D=$(mktemp -d)
failed=0
app=
want() { if [ "$2" = "$3" ]; then printf 'ok    %-52s %s\n' "$1" "$2"; else
  printf 'WRONG %-52s %s, want %s\n' "$1" "$2" "$3"
  failed=1
fi; }
ending() {
  [ $? = 0 ] && [ "$failed" = 0 ] || {
    tail -20 "$D"/*/app.log
    sudo sh -c "cat $D/*/config/logs/sonarr.debug*.txt" | grep -E "Import|Sample|DownloadedEpisode|Decision|Fatal" | grep -viE "migrat|ImportList" | tail -40
  }
  kill "$app" 2>/dev/null || true
  docker rm -f sonarr >/dev/null 2>&1 || true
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

# Both take a file that is 25 minutes long and has sound.
name=Pioneer.One.S01E01E02.1080p.WEB.x264-GRP
printf '1\n00:00:05,000 --> 00:00:07,000\nIt fell from the sky.\n' >"$D/en.srt"
ffmpeg -v error -f lavfi -i color=black:s=1920x1080:r=1 -f lavfi -i anullsrc=r=8000:cl=mono -i "$D/en.srt" -t 1500 -map 0:v -map 1:a -map 2:s -c:v libx264 -preset ultrafast -c:a aac -b:a 8k -c:s srt -metadata:s:s:0 language=eng "$D/$name.mkv"
go build -o "$D/subflux" ./cmd/subflux

# trial is the whole trial beside one Sonarr.
trial() { # version image
  echo "--- Sonarr $1"
  local H=$D/$1 key id
  mkdir -p "$H/data" "$H/tv" "$H/downloads/$name" "$H/config"
  echo "a folder without a series" >"$H/tv/readme" # an empty one looks like a disk that is not mounted
  key=$(openssl rand -hex 16)
  echo "<Config><ApiKey>$key</ApiKey><LogLevel>debug</LogLevel></Config>" >"$H/config/config.xml"
  cp "$D/$name.mkv" "$H/downloads/$name/"
  sudo chown -R 1000:1000 "$H/config" "$H/tv" "$H/downloads"
  sudo chmod -R a+rX "$D"
  docker run -d --name sonarr -p 127.0.0.1:18989:8989 -v "$H/config:/config" -v "$H/tv:/tv" -v "$H/downloads:/downloads" "$2" >/dev/null
  sonarr() { # method path [body]
    curl -sS --fail-with-body -X "$1" -H "X-Api-Key: $key" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://127.0.0.1:18989/api/v3$2"
  }
  version() { sonarr GET /system/status | jq -r '.version|split(".")[0]'; }
  want "Sonarr runs" "$(within 120 "$1" version)" "$1"
  sonarr POST /rootfolder '{"path":"/tv"}' >/dev/null
  sonarr PUT /config/naming "$(sonarr GET /config/naming | jq -c '.renameEpisodes=false')" >/dev/null
  id=$(sonarr POST /series "$(sonarr GET '/series/lookup?term=tvdb:170551' | jq -c '.[0]+{qualityProfileId:1,rootFolderPath:"/tv",monitored:true,seasonFolder:true,addOptions:{searchForMissingEpisodes:false}}')" | jq .id)
  known() { sonarr GET "/episode?seriesId=$id" | jq 'length>5'; }
  want "it knows the episodes" "$(within 60 true known)" true

  "$D/subflux" -data "$H/data" -shift 20000 >"$H/app.log" 2>&1 &
  app=$!
  c() { "$D/subflux" -data "$H/data" call "$@" 2>/dev/null; }
  healthy() { "$D/subflux" -ops 127.0.0.1:28375 health && echo well; }
  want "subflux runs" "$(within 30 well healthy)" well
  save() { c "settings.save_$1" - >/dev/null; }
  save folders <<<"{\"If-Match\":\"\\\"default\\\"\",\"media\":[\"$H/tv\"]}"
  save languages <<<'{"If-Match":"\"default\"","wanted":[{"language":"fr","kinds":["plain"]}],"rules":[],"close_forms":false,"ignored":["pgs"]}'
  save sources <<<"{\"If-Match\":\"\\\"default\\\"\",\"sources\":[{\"id\":\"series\",\"kind\":\"sonarr\",\"url\":\"http://127.0.0.1:18989\",\"key\":{\"value\":\"$key\"},\"paths\":[{\"there\":\"/tv\",\"here\":\"$H/tv\"}],\"leave_out\":[]}]}"
  listed() { c titles.list '{}' | jq -c '[.items[0].id,.items[0].kind,.items[0].files,.counts.show.missing]'; }
  want "a series without a file is listed" "$(within 30 '["series-tvdb-170551","series",0,0]' listed)" '["series-tvdb-170551","series",0,0]'
  want "no problem" "$(c problems.list | jq -c '[.items[].code]')" '[]'

  sonarr POST /command "{\"name\":\"DownloadedEpisodesScan\",\"path\":\"/downloads/$name\"}" >/dev/null
  has() { sonarr GET "/episodefile?seriesId=$id" | jq length; }
  want "Sonarr took the download" "$(within 60 1 has)" 1
  local begun=$SECONDS
  want "subflux notices it, and that French is missing" "$(within 60 '["series-tvdb-170551","series",1,1]' listed)" '["series-tvdb-170551","series",1,1]'
  echo "      after $((SECONDS - begun)) seconds"
  detail() { c titles.get '{"title":"series-tvdb-170551"}'; }
  want "one file with two episodes" "$(detail | jq -c '[.videos[0].episodes[]|.season,.number]')" '[1,1,1,2]'
  want "with what is inside it" "$(detail | jq -c '[.videos[0].tracks[]|.language,.format]')" '["en","srt"]'
  want "by season: none in the second" "$(c titles.get '{"title":"series-tvdb-170551","season":2}' | jq '.videos|length')" 0

  sonarr PUT /config/naming "$(sonarr GET /config/naming | jq -c '.renameEpisodes=true')" >/dev/null
  file() { sonarr GET "/episodefile?seriesId=$id" | jq '.[0].id'; }
  sonarr POST /command "{\"name\":\"RenameFiles\",\"seriesId\":$id,\"files\":[$(file)]}" >/dev/null
  path() { detail | jq -r '.videos[0].path|split("/")[-1]|test("^Pioneer One - ")'; }
  want "a renamed file is known under its new name" "$(within 60 true path)" true
  sonarr DELETE "/episodefile/$(file)" >/dev/null
  want "a deleted file misses nothing any more" "$(within 60 '["series-tvdb-170551","series",0,0]' listed)" '["series-tvdb-170551","series",0,0]'
  want "no key in the log" "$(grep -c "$key" "$H/app.log" || true)" 0
  kill "$app"
  wait "$app" || true
  docker rm -f sonarr >/dev/null
}
trial 5 "$sonarr5"
trial 4 "$sonarr4"
exit $failed
