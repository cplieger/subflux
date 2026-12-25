#!/usr/bin/env bash
# One day of subflux without a page, a library or an account anywhere: an invented
# Radarr and an invented site (cmd/invented) with films of a few kilobytes. Needs
# ffmpeg, jq, curl and python3. Prints codes, never secrets.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
D=$(mktemp -d)
mkdir "$D/data" "$D/films" "$D/bin"
# Ports of its own, so that two walks do not meet.
N=$((12000 + RANDOM % 20000))
R=127.0.0.1:$((N + 9000))
export SUBFLUX_INVENTED=http://$R
# Built twice: the first one writes the description the second one carries.
go run -tags invented ./cmd/subflux -describe "$D/openapi.json" 2>/dev/null
echo "{\"Replace\":{\"$PWD/cmd/subflux/openapi.json\":\"$D/openapi.json\"}}" >"$D/overlay.json"
go build -tags invented -overlay "$D/overlay.json" -o "$D/bin/subflux" ./cmd/subflux && go build -o "$D/bin/invented" ./cmd/invented || exit 1
BIN=$D/bin/subflux
LOG=$D/app.log
JAR=$D/jar
CA=$D/data/tls-public/bundle.pem
S=https://127.0.0.1:$((N + 8374))
P=http://127.0.0.1:$((N + 8373))
J='Content-Type: application/json'
FAILED=0
APP=
"$D/bin/invented" -listen "$R" -media "$D/films" -films 6 >"$D/invented.log" 2>&1 &
INV=$!
trap 'kill $APP $INV 2>/dev/null; wait $APP 2>/dev/null; [ "$FAILED" = 0 ] && rm -r "$D" || echo "left for looking: $D"' EXIT
up() {
  "$BIN" -data "$D/data" -shift "$N" >>"$LOG" 2>&1 &
  APP=$!
  for _ in $(seq 100); do
    curl -s --cacert "$CA" -o /dev/null $S/api/health && return
    sleep 0.1
  done
  echo "the app did not start"
  FAILED=1
  exit 1
}
c() { "$BIN" -data "$D/data" "$@" 2>>"$D/err"; }
code() { jq -r '.code // "ok"' 2>/dev/null; }
want() { if [ "$2" = "$3" ]; then printf 'ok    %-58s %s\n' "$1" "$2"; else
  printf 'WRONG %-58s %s, want %s\n' "$1" "$2" "$3"
  FAILED=1
fi; }
app() { python3 -c 'import sys,hmac,base64,struct,time;s=sys.argv[1];k=base64.b32decode(s+"="*(-len(s)%8));h=hmac.new(k,struct.pack(">Q",int(time.time()//30)+int(sys.argv[2])),"sha1").digest();o=h[19]&15;print("%06d"%((struct.unpack(">I",h[o:o+4])[0]&0x7fffffff)%1000000))' "$1" "$2"; }
quiet() {
  for _ in $(seq 300); do
    [ "$(c call jobs.list | jq '[.items[]|select(.ended==null)]|length')" = 0 ] && return
    sleep 0.1
  done
  echo "a job does not end"
  FAILED=1
}
save() { # section, change: by the server's own command
  c call "settings.get_$1" | jq -c ".value$2" >"$D/new.json"
  tag=$(curl -s -D - -o /dev/null --unix-socket "$D/data/app.sock" "http://localhost/api/settings/$1" | tr -d '\r' | sed -n 's/^[Ee][Tt]ag: //p')
  curl -s --unix-socket "$D/data/app.sock" -X PUT -H "If-Match: $tag" -H "$J" -d @"$D/new.json" "http://localhost/api/settings/$1"
}
r() { curl -s -H "$H" "$@"; } # the robot, over plain HTTP
post() { if [ -n "$2" ]; then r -H "$J" -d "$2" "$P$1"; else r -X POST "$P$1"; fi; }
look() {
  post /api/looks '' >/dev/null
  quiet
}
known() {
  for _ in $(seq 100); do
    [ "$(r $P/api/titles | jq '.total>0 and .counts.show.unknown==0')" = true ] && return
    sleep 0.1
  done
  echo "not everything is known"
  FAILED=1
}
for _ in $(seq 200); do
  curl -s -o /dev/null $SUBFLUX_INVENTED/site/log && break
  sleep 0.1
done
up
want "a visitor of a fresh app" "$(curl -s --cacert "$CA" $S/api/titles | code)" not_set_up
C=$(c call people.first '{"name":"ann"}' | jq -r .code)
W='"name":"ann","password":"'$C'","new_password":"a long phrase of ann"'
E=$(curl -s --cacert "$CA" -H "$J" -d "{$W}" $S/api/sign-in)
T=$(jq -r .enrolment.secret <<<"$E")
curl -s --cacert "$CA" -c "$JAR" -H "$J" -d "{$W,\"new_second_factor\":{\"ticket\":$(jq .enrolment.ticket <<<"$E"),\"code\":\"$(app "$T" 0)\"}}" -o /dev/null $S/api/sign-in
want "the first person is in" "$(curl -s --cacert "$CA" -b "$JAR" -c "$JAR" -H "Origin: $S" -H "$J" -d '{"name":"ann","password":"a long phrase of ann","second_factor":"'"$(app "$T" 1)"'"}' $S/api/sign-in | jq -r '.in // .code')" true
K=$(curl -s --cacert "$CA" -b "$JAR" -H "Origin: $S" -H "$J" -d '{"name":"robot","holds":["library.read","library.scan","subtitles.fetch","subtitles.edit","jobs.read","problems.read","settings.read"]}' $S/api/keys | jq -r .secret)
H="Authorization: Bearer $K"

want "a wrong key of Radarr is named" "$(save sources '|.sources=[{id:"films",kind:"radarr",url:"'$SUBFLUX_INVENTED'",key:{value:"wrong"},paths:[],leave_out:[]}]' | jq -c '[.fields[]|.path,.code]')" '["sources[0].key","key_refused"]'
want "a language nobody speaks" "$(save languages '|.wanted=[{language:"??",kinds:["plain"]}]' | jq -c '[.fields[]|.path,.code]')" '["wanted[0].language","not_a_language"]'
save folders "|.media=[\"$D/films\"]" >/dev/null
save languages '|.wanted=[{language:"fr",kinds:["plain"]}]' >/dev/null
save site_invented '|.on=true' >/dev/null
want "a wrong token of Plex is named" "$(save servers "|.servers=[{id:\"plex\",kind:\"plex\",url:\"$SUBFLUX_INVENTED\",key:{value:\"wrong\"},paths:[]}]" | jq -c '[.fields[]|.path,.code]')" '["servers[0].key","key_refused"]'
want "Plex is taken" "$(save servers "|.servers=[{id:\"plex\",kind:\"plex\",url:\"$SUBFLUX_INVENTED\",key:{value:\"invented\"},paths:[{there:\"/data/films\",here:\"$D/films\"}]}]" | jq -c '.value.servers[0].key')" '{"set":true}'
save sources "|.sources=[{id:\"films\",kind:\"radarr\",url:\"$SUBFLUX_INVENTED\",key:{value:\"invented\"},paths:[],leave_out:[]}]" >/dev/null
sleep 1
quiet
want "Radarr's folder has another name here: said" "$(c call sources.list | jq -c '.items[0].unknown_folders') $(c call problems.list | jq -c '[.items[].code]')" '["/movies"] ["folder_unknown"]'
want "Radarr is taken, its key unread" "$(save sources "|.sources=[{id:\"films\",kind:\"radarr\",url:\"$SUBFLUX_INVENTED\",key:{value:\"invented\"},paths:[{there:\"/movies\",here:\"$D/films\"}],leave_out:[]}]" | jq -c '.value.sources[0].key')" '{"set":true}'
sleep 1
quiet
want "and it is over" "$(c call problems.list | jq -c '[.items[].code]')" '[]'
want "every film misses its French" "$(r $P/api/titles | jq -c '[.total,.counts.show.missing]')" '[6,6]'
one=$(r "$P/api/titles?text=nine" | jq -r '.items[0].id')
want "a film: what is inside it" "$(r $P/api/titles/"$one" | jq -c '[.videos[0].tracks[]|.language,.format]')" '["en","srt"]'

want "robot searches one" "$(post /api/searches "{\"title\":\"$one\"}" | jq -r .how)" started
quiet
F=$(r $P/api/titles/"$one" | jq -c '.videos[0]')
V=$(jq -r .id <<<"$F")
want "it is there, from the nearest release" "$(jq -c '[.wants[0].have,(.subtitles[0]|.ours,.release)]' <<<"$F")" '["there",true,"Nine.Rivers.North.1982.1080p.BluRay-SAME"]'
file=$(find "$D/films" -name 'Nine*.fr.srt')
want "and moved to where people speak" "$(sed -n 2p "$file" | cut -c1-9)" "00:00:22,"
want "with a line in the history" "$(r $P/api/titles/"$one"/history | jq -c '[.items[0]|.what,.by_hand]')" '["saved",false]'

told() { # what Plex was told to read again, once there is something
  local got=null
  for _ in $(seq 30); do
    got=$(curl -s $SUBFLUX_INVENTED/control/plex)
    [ "$got" != null ] && break
    sleep 1
  done
  echo "$got"
}
want "Plex is told of it" "$(told)" '["102"]'
want "and in the history of everything" "$(r "$P/api/history?what=saved" | jq -c --arg id "$one" '[.items[]|.title==$id,(.of|startswith("Nine")),.what]')" '[true,true,"saved"]'

# A person's own choice.
O=$(post /api/titles/"$one"/videos/"$V"/offers '{"language":"fr","kind":"plain"}')
want "offers, the best first, another film's left out" "$(jq -c '[.items[]|.release|split(".")[-1]]' <<<"$O")" '["BluRay-SAME","WEB-DL-OTHER"]'
want "robot takes the other one" "$(post /api/titles/"$one"/videos/"$V"/offers/"$(jq -r '.items[1].id' <<<"$O")" '' | jq -r .why)" ""
F=$(r $P/api/titles/"$one" | jq -c '.videos[0]')
want "it took the place of the first, locked" "$(jq -c '[.wants[0].locked,(.subtitles|length),.subtitles[0].release]' <<<"$F")" '[true,1,"Nine.Rivers.North.1982.720p.WEB-DL-OTHER"]'
U=$P/api/titles/$one/videos/$V/subtitles
ID=$(jq -r '.subtitles[0].id' <<<"$F")
SUM=$(jq -r '.subtitles[0].checksum' <<<"$F")
was=$(sed -n 2p "$file")
r -H "$J" -d "{\"checksum\":\"$SUM\",\"offset\":2500,\"rate\":1}" "$U"/"$ID"/timing >/dev/null
SUM=$(r "$U"/"$ID" | jq -r .checksum)
want "moved by hand, it is seen to be late" "$(r -H "$J" -d "{\"checksum\":\"$SUM\"}" "$U"/"$ID"/proposal | jq -c '[(.offset<-2400 and .offset>-2600),.sure]')" '[true,true]'
r -H "$J" -d "{\"checksum\":\"$SUM\"}" "$U"/"$ID"/original >/dev/null
want "and given back the timing of its maker" "$(sed -n 2p "$file")" "$was"
want "of what it was before: refused" "$(r -X DELETE "$U/$ID?checksum=$SUM" | code)" changed
printf '1\n00:00:01,000 --> 00:00:02,000\nA person wrote this.\n' >"$D/own.srt"
want "robot uploads one for the deaf" "$(r -H 'Content-Type: application/octet-stream' --data-binary @"$D/own.srt" "$U?language=fr&kind=sdh" | jq -r .name)" "Nine Rivers North (1982).fr.sdh.srt"
cp "$D/own.srt" "$D/films/Nine Rivers North (1982)/Nine Rivers North (1982).nl.srt"
look
ID=$(r $P/api/titles/"$one" | jq -r '.videos[0].subtitles[]|select(.language=="nl").id')
SUM=$(r "$U"/"$ID" | jq -r .checksum)
want "somebody's own file is not robot's to delete" "$(curl -s --cacert "$CA" -H "$H" -X DELETE "$S/${U#"$P/"}/$ID?checksum=$SUM" | jq -r .detail.permission)" subtitles.delete

r -H "$J" -d "{\"checksum\":\"$SUM\",\"offset\":300,\"rate\":1}" "$U"/"$ID"/timing >/dev/null
SUM=$(r "$U"/"$ID" | jq -r .checksum)
want "nor after robot changed its timing" "$(curl -s --cacert "$CA" -H "$H" -X DELETE "$S/${U#"$P/"}/$ID?checksum=$SUM" | jq -r .detail.permission)" subtitles.delete

# Kills in the middle of the work.
gets() { curl -s $SUBFLUX_INVENTED/site/log | jq -r '.[]|select(startswith("get"))' | sort; }
for i in 1 2 3 4 5 6 7 8; do
  for t in $(r "$P/api/titles?show=missing" | jq -r '.items[].id'); do post /api/searches "{\"title\":\"$t\"}" >/dev/null; done
  sleep "0.0$((RANDOM % 9))"
  [ "$i" = 8 ] && quiet
  kill -9 $APP
  wait $APP 2>/dev/null
  up
  known
done
for t in $(r "$P/api/titles?show=missing" | jq -r '.items[].id'); do post /api/searches "{\"title\":\"$t\"}" >/dev/null; done
quiet
want "what was fetched was fetched once" "$(gets | uniq -d | wc -l)" 0
# A kill in the very moment of the fetch: nobody knows whether the site counted it,
# so the app lets it be for a day. A person need not wait.
for t in $(r "$P/api/titles?show=missing" | jq -r '.items[].id'); do
  F=$(r $P/api/titles/"$t" | jq -c '.videos[0]')
  want "one that a kill met while it was fetched" "$(jq -r '.wants[0].last.why' <<<"$F")" all_tried
  at=$P/api/titles/$t/videos/$(jq -r .id <<<"$F")/offers
  r -X POST "$at/$(r -H "$J" -d '{"language":"fr","kind":"plain"}' "$at" | jq -r '.items[0].id')" >/dev/null
done
want "after eight kills: nothing is missing" "$(r $P/api/titles | jq -c .counts.show.missing)" 0
want "one French file for each film" "$(find "$D/films" -name '*.fr.srt' | wc -l) $(find "$D/films" -name '*.fr.*.srt' ! -name '*sdh*' | wc -l)" "6 0"
want "each of them whole" "$(for f in "$D"/films/*/*.fr.srt; do grep -c -- '-->' "$f"; done | sort -u)" 300
want "nothing half is left" "$(find "$D/films" -name '.*' -newermt '1 hour ago' ! -name '.' | grep -vc atomicfile)" 0

# A disk that goes away, and a new film.
mv "$D/films" "$D/away"
mkdir "$D/films"
look
want "the folder is away: said aloud" "$(r $P/api/problems | jq -c '[.items[].code]')" '["folder_away"]'
want "and nothing is called missing" "$(r $P/api/titles | jq -c '.counts.show|[.missing,.unknown]')" '[0,6]'
rmdir "$D/films"
mv "$D/away" "$D/films"
look
want "back again: nothing was forgotten" "$(r $P/api/titles/"$one" | jq -c '[.videos[0].subtitles[]|select(.ours)]|length')" 2
save search '|.by_itself="save"' >/dev/null
sleep 1
quiet
told >/dev/null
curl -s -X POST $SUBFLUX_INVENTED/control/plex/away
curl -s -X POST $SUBFLUX_INVENTED/control/film/7
for _ in $(seq 45); do
  [ -n "$(find "$D/films" -name 'Winter*.fr.srt')" ] && break
  sleep 1
done
want "a new film gets its subtitle by itself" "$(find "$D/films" -name 'Winter*.fr.srt' | wc -l)" 1
for _ in $(seq 30); do
  [ "$(r $P/api/problems | jq -c '[.items[].code]')" = '["server_unreachable"]' ] && break
  sleep 1
done
want "Plex is away: said" "$(r $P/api/problems | jq -c '[.items[].code]')" '["server_unreachable"]'
curl -s -X POST $SUBFLUX_INVENTED/control/plex/back
# With all that changed meanwhile.
for _ in $(seq 60); do
  curl -s $SUBFLUX_INVENTED/control/plex >>"$D/plex.log"
  grep -q '"107"' "$D/plex.log" && break
  sleep 1
done
want "it is told when it is back" "$(grep -c '"107"' "$D/plex.log") $(r $P/api/problems | jq -c '[.items[].code]')" '1 []'

# To look first: a new film's subtitle is fetched and timed, and not saved.
save search '|.by_itself="choose"' >/dev/null
curl -s -X POST $SUBFLUX_INVENTED/control/film/8
for _ in $(seq 45); do
  [ "$(r $P/api/choices | jq .total)" = 1 ] && break
  sleep 1
done
want "what it would have saved" "$(r $P/api/choices | jq -c '[.items[]|.of,.language,.checked,(.release|split("-")[-1])]')" '["The Glass Ferry","fr",true,"SAME"]'
U=$P/api/titles/$(r $P/api/choices | jq -r '.items[0]|.title+"/videos/"+.video')
want "its text, timed" "$(r "$U/choice?language=fr" | jq -r .text | sed -n 2p | cut -c1-9) $(find "$D/films" -name 'The Glass*.srt' | wc -l)" "00:00:22, 0"
save search '|.by_itself="save"' >/dev/null

# The films get another name in the container: another mount, both settings changed.
mv "$D/films" "$D/moved"
save folders "|.media=[\"$D/moved\"]" >/dev/null
save sources "|.sources[0].paths[0].here=\"$D/moved\"" >/dev/null
known
want "in another place it knows its files again" "$(r "$P/api/titles/$one" | jq -c '[.videos[0].subtitles[]|select(.ours)]|length')" 2
mv "$D/moved" "$D/films"
save folders "|.media=[\"$D/films\"]" >/dev/null
save sources "|.sources[0].paths[0].here=\"$D/films\"" >/dev/null
known
want "and back" "$(r "$P/api/titles/$one" | jq -c '[.videos[0].subtitles[]|select(.ours)]|length')" 2

# The source is taken out of the settings, and comes back.
c call settings.get_sources | jq -c '.value.sources' >"$D/sources"
want "its key does not go to another address" "$(save sources '|.sources[0].url="http://127.0.0.1:1"' | jq -c '[.fields[].code]')" '["secret_needed"]'
save sources '|.sources=[]' >/dev/null
for _ in $(seq 50); do
  [ "$(r $P/api/titles | jq .total)" = 0 ] && break
  sleep 0.1
done
want "without Radarr there is no film" "$(r $P/api/titles | jq .total) $(r $P/api/titles/"$one" | code)" "0 no_such_title"
save sources "|.sources=[$(jq -c '.[0]|.key={value:"invented"}' "$D/sources")]" >/dev/null
known
want "with it the films are back, and the lock" "$(r $P/api/titles | jq .total) $(r $P/api/titles/"$one" | jq -c '.videos[0].wants[0].locked')" "8 true"

# A series beside the films.
save sources "|.sources+=[{id:\"series\",kind:\"sonarr\",url:\"$SUBFLUX_INVENTED\",key:{value:\"invented\"},paths:[{there:\"/movies\",here:\"$D/films\"}],leave_out:[]}]" >/dev/null
known
show=series-tvdb-990001
for _ in $(seq 100); do
  [ "$(r "$P/api/titles?text=salt%20road" | jq '.items[0]|.files==3 and .unknown==0')" = true ] && break
  sleep 0.1
done
want "a series with what it misses" "$(r $P/api/titles?text=salt%20road | jq -c '[.items[]|.id,.kind,.files,.missing]')" "[\"$show\",\"series\",3,3]"
want "one file with two episodes" "$(r $P/api/titles/$show | jq -c '[.videos[]|[.episodes[].number]]|sort')" '[[1],[2],[3,4]]'
first=$(r $P/api/titles/$show | jq -r '.videos[]|select(.episodes[0].number==1)|.id')
want "robot searches one episode" "$(post /api/searches "{\"title\":\"$show\",\"video\":\"$first\"}" | jq -r .how)" started
quiet
want "it has the one for it, not its neighbour's" "$(find "$D/films/The Salt Road" -name '*.fr.srt' | wc -l) $(r $P/api/titles/$show/history | jq -c '[.items[]|.release|split(".")[3]]')" '1 ["S01E01"]'
want "and then the season" "$(post /api/searches "{\"title\":\"$show\",\"season\":1}" | jq -r .how)" started
quiet
want "where a part is not enough" "$(r $P/api/titles/$show | jq -c '[.missing,(.videos[]|select(.episodes|length==2)|.wants[0].last.why)]')" '[1,"part_only"]'
r -X PUT -H "$J" -d "{\"language\":\"fr\",\"kind\":\"plain\",\"locked\":true,\"video\":\"$first\"}" $P/api/titles/$show/lock >/dev/null
curl -s -X POST $SUBFLUX_INVENTED/control/renumber
for _ in $(seq 45); do
  [ "$(r "$P/api/titles/$show" | jq -c '[.videos[]|[.episodes[].number]]|sort')" = '[[3,4],[11],[12]]' ] && break
  sleep 1
done
want "Sonarr numbers it anew: noticed" "$(r $P/api/titles/$show | jq -c '[.videos[]|[.episodes[].number]]|sort')" '[[3,4],[11],[12]]'
want "and the lock went along" "$(r $P/api/titles/$show | jq -c '[.videos[]|select(.wants[0].locked)|.episodes[0].number]')" '[11]'

# A copy, a change, the copy back.
JID=$(c call copy.start | jq -r .job.id)
quiet
NAME=$(c call copies.list | jq -r '.items[0].name')
want "a copy" "$(c call jobs.get "{\"id\":\"$JID\"}" | jq -r .state)" "done"
r -X PUT -H "$J" -d '{"language":"fr","kind":"plain","locked":false}' $P/api/titles/"$one"/lock >/dev/null
want "the lock is off" "$(r $P/api/titles/"$one" | jq -c '.videos[0].wants[0].locked')" false
kill $APP
wait $APP
want "brought back" "$(c restore "$NAME" 2>/dev/null | grep -c 'subflux.db is back')" 1
up
known
want "it says that it is well" "$(c -ops "127.0.0.1:$((N + 8375))" health && echo well)" well
want "the lock is on again, and so is the history" "$(r $P/api/titles/"$one" | jq -c '.videos[0].wants[0].locked') $(r $P/api/titles/"$one"/history | jq '.items|length>3')" "true true"
want "secrets in the log" "$(grep -c -e "$C" -e "$K" -e "$T" -e '"invented"' -e 'X-Api-Key' "$LOG")" 0
want "paths in the log" "$(grep -c -e "$D/films/" "$LOG")" 0
grep -E 'level=ERROR| ERROR |panic' "$LOG" | sort | uniq -c | head
exit $FAILED
