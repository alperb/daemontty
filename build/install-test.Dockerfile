# Throwaway Debian with systemd, for scripts/test-install.sh only.
FROM debian:12
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq systemd systemd-sysv ca-certificates curl >/dev/null \
 && rm -f /lib/systemd/system/multi-user.target.wants/* /etc/systemd/system/*.wants/* /lib/systemd/system/sysinit.target.wants/systemd-tmpfiles-setup*
STOPSIGNAL SIGRTMIN+3
CMD ["/lib/systemd/systemd"]
