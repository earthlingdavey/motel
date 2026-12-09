#!/bin/sh
# Run by the Dockerfile's check stage, on a Debian 13 that holds only
# the packages the README tells the operator to install, with the
# release directory as its argument. It refuses the release when:
#  - the binary is statically linked: the shim cannot reach a static
#    program, which would then listen on TCP, as the -alpine image's
#    would;
#  - the binary or the shim needs a library that Debian does not give
#    it, a newer glibc included;
#  - under the shim, as the app block starts it, no unix socket
#    appears, /alive does not answer 200 over it, or anything listens on
#    TCP: the port Vaultwarden was told, or one the shim's rule does not
#    name. A build step has a network namespace of its own, so any
#    listener here is the release's.
set -eu
cd "$1"
for f in vaultwarden ip2unix libip2unix.so; do
	out=$(ldd "./$f" 2>&1) || true
	case $out in
	*'not a dynamic executable'* | *'statically linked'*)
		echo "$f is statically linked: the shim cannot reach it, and it would listen on TCP" >&2
		exit 1
		;;
	*'not found'*)
		echo "$f needs what this Debian 13, with only libmariadb3 and libpq5 installed, does not have:" >&2
		echo "$out" >&2
		exit 1
		;;
	*'=>'*) ;;
	*)
		echo "ldd $f: $out" >&2
		exit 1
		;;
	esac
done
data=$(mktemp -d)
DATA_FOLDER=$data ./vaultwarden --version
DATA_FOLDER=$data WEB_VAULT_FOLDER=web-vault ROCKET_ADDRESS=127.0.0.1 ROCKET_PORT=8000 \
	./ip2unix -r in,port=8000,path="$data/vw.sock" ./vaultwarden >"$data/log" 2>&1 &
pid=$!
n=0
until [ -S "$data/vw.sock" ]; do
	n=$((n + 1))
	if [ $n -gt 300 ] || ! kill -0 $pid 2>/dev/null; then
		echo "no unix socket after $((n / 10)) s: the shim did not take hold" >&2
		cat "$data/log" >&2
		exit 1
	fi
	sleep 0.1
done
# bash's /dev/tcp, under the shim's outgoing rule: the request goes over
# the unix socket, and this image needs no HTTP client, whose libraries
# could stand in for one the binary lacks.
answer=$(./ip2unix -r out,port=8000,path="$data/vw.sock" bash -c \
	'exec 3<>/dev/tcp/127.0.0.1/8000; printf "GET /alive HTTP/1.0\r\nHost: localhost\r\n\r\n" >&3; head -n 1 <&3') || true
case $answer in
*' 200 '*) ;;
*)
	echo "/alive over the unix socket answered: $answer" >&2
	cat "$data/log" >&2
	exit 1
	;;
esac
# A listening socket in the kernel's tables is state 0A; the local
# address is in hex, port 8000 being :1F40.
listening=$(awk '$4 == "0A" { print $2 }' /proc/net/tcp /proc/net/tcp6)
if [ -n "$listening" ]; then
	echo "something listens on TCP (address:port, in hex): $listening" >&2
	cat "$data/log" >&2
	exit 1
fi
kill $pid
wait $pid || true
rm -rf "$data"
echo "checked: dynamically linked, every library found, /alive over the unix socket, no TCP listener"
