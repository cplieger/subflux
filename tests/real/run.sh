#!/usr/bin/env bash
# subflux beside a real Radarr, which is thrown away afterwards. A film is
# downloaded, renamed and deleted there, and each time subflux has to notice it.
# No subtitle site is asked. Needs Docker, ffmpeg, jq, Go and the internet; run
# it on a machine that is thrown away too.
# shellcheck disable=SC2329 # some functions are called by the trap and by within
set -euo pipefail
cd "$(dirname "$0")/../.."
radarr=${RADARR_IMAGE:-ghcr.io/hotio/radarr:release-7.1.2.11103@sha256:c953b516b76f7966c649447e9528599e33febad1a361182775cdcee1c61c22c4}
D=$(mktemp -d)
mkdir "$D/data" "$D/movies" "$D/downloads" "$D/config"
failed=0
want() { if [ "$2" = "$3" ]; then printf 'ok    %-52s %s\n' "$1" "$2"; else
  printf 'WRONG %-52s %s, want %s\n' "$1" "$2" "$3"
  failed=1
fi; }

ending() {
  [ $? = 0 ] && [ "$failed" = 0 ] || { tail -20 "$D/app.log"; sudo sh -c "cat $D/config/logs/radarr.debug*.txt" | grep -E "Import|Sample|DownloadedMovie|Decision|Fatal" | grep -viE "migrat|ImportList" | tail -40; }
  kill "$app" 2>/dev/null || true
  docker rm -f radarr >/dev/null 2>&1 || true
}
app=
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

key=$(openssl rand -hex 16)
echo "<Config><ApiKey>$key</ApiKey><LogLevel>debug</LogLevel></Config>" >"$D/config/config.xml"
echo "a folder without a film" >"$D/movies/readme" # an empty one looks like a disk that is not mounted
sudo chown -R 1000:1000 "$D/config" "$D/movies" "$D/downloads"
sudo chmod -R a+rX "$D"
docker run -d --name radarr -p 127.0.0.1:17878:7878 -v "$D/config:/config" -v "$D/movies:/movies" -v "$D/downloads:/downloads" "$radarr" >/dev/null
radarr() { # method path [body]
  curl -sS --fail-with-body -X "$1" -H "X-Api-Key: $key" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://127.0.0.1:17878/api/v3$2"
}
version() { radarr GET /system/status | jq -r .appName; }
want "Radarr runs" "$(within 120 Radarr version)" Radarr
radarr GET /system/status | jq -r '.version'

radarr POST /rootfolder '{"path":"/movies"}' >/dev/null
radarr PUT /config/naming "$(radarr GET /config/naming | jq -c '.renameMovies=false')" >/dev/null
film=$(radarr GET '/movie/lookup?term=tmdb:10331' | jq -c '.[0]+{qualityProfileId:1,rootFolderPath:"/movies",monitored:true,addOptions:{searchForMovie:false}}')
id=$(radarr POST /movie "$film" | jq .id)

go build -o "$D/subflux" ./cmd/subflux
"$D/subflux" -data "$D/data" -shift 20000 >"$D/app.log" 2>&1 &
app=$!
c() { "$D/subflux" -data "$D/data" call "$@" 2>/dev/null; }
healthy() { "$D/subflux" -ops 127.0.0.1:28375 health && echo well; }
want "subflux runs" "$(within 30 well healthy)" well
save() { c "settings.save_$1" - >/dev/null; }
save folders <<<"{\"If-Match\":\"\\\"default\\\"\",\"media\":[\"$D/movies\"]}"
save languages <<<'{"If-Match":"\"default\"","wanted":[{"language":"fr","kinds":["plain"]}],"rules":[],"close_forms":false,"ignored":["pgs"]}'
save sources <<<"{\"If-Match\":\"\\\"default\\\"\",\"sources\":[{\"id\":\"films\",\"kind\":\"radarr\",\"url\":\"http://127.0.0.1:17878\",\"key\":{\"value\":\"$key\"},\"paths\":[{\"there\":\"/movies\",\"here\":\"$D/movies\"}],\"leave_out\":[]}]}"
listed() { c titles.list '{}' | jq -c '[.total,.counts.show.missing]'; }
want "a film without a file is listed, nothing is missing" "$(within 30 '[1,0]' listed)" '[1,0]'
want "no problem" "$(c problems.list | jq -c '[.items[].code]')" '[]'

# A download: 25 minutes long, since Radarr takes a short one for a sample.
name=Night.of.the.Living.Dead.1968.1080p.BluRay.x264-GRP
mkdir "$D/in"
printf '1\n00:00:05,000 --> 00:00:07,000\nThey are coming.\n' >"$D/in/en.srt"
ffmpeg -v error -f lavfi -i color=black:s=1920x1080:r=1 -i "$D/in/en.srt" -t 1500 -map 0:v -map 1:s -c:v libx264 -preset ultrafast -c:s srt -metadata:s:s:0 language=eng "$D/in/$name.mkv"
sudo install -d -o 1000 -g 1000 "$D/downloads/$name"
sudo install -o 1000 -g 1000 -m 644 "$D/in/$name.mkv" "$D/downloads/$name/"
radarr POST /command "{\"name\":\"DownloadedMoviesScan\",\"path\":\"/downloads/$name\"}" | jq -c '[.commandName,.status]'
has() { radarr GET "/movie/$id" | jq .hasFile; }
sleep 5
radarr GET "/manualimport?folder=/downloads/$name&filterExistingFiles=false" | jq -c '.[]|[.movie.title,.quality.quality.name,[.rejections[].reason]]'
want "Radarr took the download" "$(within 60 true has)" true
begun=$SECONDS
want "subflux notices it, and that French is missing" "$(within 60 '[1,1]' listed)" '[1,1]'
echo "      after $((SECONDS - begun)) seconds"
one=$(c titles.list '{}' | jq -r '.items[0].id')
want "under its public number" "$one" movie-tmdb-10331
detail() { c titles.get "{\"title\":\"$one\"}"; }
want "with what is inside it" "$(detail | jq -c '[.videos[0].tracks[]|.language,.format]')" '["en","srt"]'

radarr PUT /config/naming "$(radarr GET /config/naming | jq -c '.renameMovies=true')" >/dev/null
file() { radarr GET "/moviefile?movieId=$id" | jq '.[0].id'; }
radarr POST /command "{\"name\":\"RenameFiles\",\"movieId\":$id,\"files\":[$(file)]}" >/dev/null
path() { detail | jq -r '.videos[0].path|split("/")[-1]|test("^Night of the Living Dead")'; }
want "a renamed file is known under its new name" "$(within 60 true path)" true
want "and French is still missing" "$(within 30 '[1,1]' listed)" '[1,1]'

radarr DELETE "/moviefile/$(file)" >/dev/null
want "a deleted file misses nothing any more" "$(within 60 '[1,0]' listed)" '[1,0]'
docker stop radarr >/dev/null
problems() { c problems.list | jq -c '[.items[].code]'; }
want "a Radarr that is off is said" "$(within 90 '["source_unreachable"]' problems)" '["source_unreachable"]'
want "and the film stays" "$(listed)" '[1,0]'
docker start radarr >/dev/null
want "it is over when it is back" "$(within 120 '[]' problems)" '[]'
want "no key in the log" "$(grep -c "$key" "$D/app.log" || true)" 0
exit $failed
