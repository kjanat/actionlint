#!/bin/sh
export PATH=/bin:/sbin:/usr/bin:/usr/sbin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mkdir -p /tmp /workspace /run/actionlint-files
stty -echo
printf 'actionlint-ready\n'
while IFS= read -r line; do
	case "$line" in
		data\ *)
			printf '%s' "${line#data }" >>/tmp/al-request.b64
			printf 'actionlint-ack\n'
			;;
		exec)
			base64 -d /tmp/al-request.b64 >/tmp/al-request.sh || exit 1
			rm /tmp/al-request.b64
			: >/run/actionlint-files/env
			: >/run/actionlint-files/output
			: >/run/actionlint-files/path
			: >/run/actionlint-files/state
			capture=$(mktemp -d /tmp/al-step.XXXXXXXX) || exit 1
			sh /tmp/al-request.sh "$capture" </dev/null >"$capture/stdout" 2>"$capture/stderr"
			status=$?
			printf 'actionlint-result %d\n' "$status"
			for file in "$capture/stdout" "$capture/stderr" /run/actionlint-files/env /run/actionlint-files/output /run/actionlint-files/path /run/actionlint-files/state; do
				if [ "$(wc -c <"$file")" -gt 1048576 ]; then
					printf '!'
					case "$file" in "$capture"/*) ;; *)
						printf '\n'
						continue
						;;
					esac
				fi
				head -c 1048576 "$file" | base64 -w 0
				printf '\n'
			done
			rm -rf "$capture"
			;;
		stop) exec poweroff -f ;;
	esac
done
