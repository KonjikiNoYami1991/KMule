#!/usr/bin/env bash
# Mounts a physical drive (a USB hard disk, for example) at a fixed place,
# now and at every boot, so that KMule can use it. Run as root on the machine
# the drive is plugged into: the Proxmox host, the Docker host or the server.
#
#   ./scripts/mount-disk.sh --list
#   ./scripts/mount-disk.sh UUID=1234-ABCD /mnt/kmule/usb1 [ro] [uid=N] [gid=N]
#   ./scripts/mount-disk.sh LABEL=Films    /mnt/kmule/films
#
# The drive is named by the UUID or the label of its file system, never by a
# device name such as /dev/sdb1, which changes from one boot to the next.
#
# What it does, and what it never does:
# - it never formats and never repairs: a partition without a file system
#   it can mount is refused;
# - the line it adds to /etc/fstab has "nofail", so the machine boots
#   normally when the drive is not plugged in;
# - the empty folder the drive is mounted on is made read-only for everyone
#   (immutable where the file system allows it), so that nothing is written
#   to the system disk by mistake while the drive is missing;
# - uid= and gid= give the files of a drive without Unix permissions (NTFS,
#   exFAT, FAT) to that user; on other file systems they are not used.
#
# DRY_RUN=1 prints what would be done and changes nothing.
set -euo pipefail

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
run() { if [ -n "${DRY_RUN:-}" ]; then printf 'would run: %s\n' "$*"; else "$@"; fi; }

if [ "${1:-}" = "--list" ]; then
  command -v lsblk >/dev/null || die "lsblk is not installed (package util-linux)"
  echo "Drives and their partitions. TRAN usb marks a USB drive; take the UUID (or the LABEL) from the line of the partition you want, the one with a FSTYPE."
  lsblk -o NAME,SIZE,TRAN,FSTYPE,LABEL,UUID,MOUNTPOINT,MODEL
  exit 0
fi

SPEC=${1:-}; DEST=${2:-}
[ -n "$SPEC" ] && [ -n "$DEST" ] || { sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
shift 2
RO=; OWNER_UID=; OWNER_GID=
for opt in "$@"; do
  case "$opt" in
    ro) RO=1 ;;
    uid=*) OWNER_UID=${opt#uid=} ;;
    gid=*) OWNER_GID=${opt#gid=} ;;
    *) die "unknown option: $opt" ;;
  esac
done
case "$OWNER_UID$OWNER_GID" in *[!0-9]*) die "uid and gid must be numbers" ;; esac
case "$SPEC" in UUID=?*|LABEL=?*) ;; *) die "name the drive as UUID=... or LABEL=...; see: $0 --list" ;; esac
case "$SPEC" in *[[:space:]\\\"\'\#,]*) die "this UUID or label has characters that /etc/fstab cannot hold: use the UUID" ;; esac
case "$DEST" in /*) ;; *) die "the folder must be an absolute path: $DEST" ;; esac
case "$DEST" in *[[:space:]\\\"\'\#,]*) die "the folder name must not contain spaces, quotes, commas or #: $DEST" ;; esac
DEST=${DEST%/}
case "$DEST" in ""|/|/bin|/boot|/dev|/etc|/home|/lib|/lib64|/proc|/root|/run|/sbin|/sys|/tmp|/usr|/var) die "refusing to mount over $DEST/" ;; esac
[ -n "${DRY_RUN:-}" ] || [ "$(id -u)" = 0 ] || die "run this as root"

DEV=$(blkid -l -o device -t "$SPEC" 2>/dev/null || true)
[ -n "$DEV" ] || die "no drive with $SPEC is plugged in; see: $0 --list"
FSTYPE=$(blkid -o value -s TYPE "$DEV" 2>/dev/null || true)
OPTS=nofail,x-systemd.device-timeout=15s
OWN=
[ -z "$OWNER_UID" ] || OWN=",uid=$OWNER_UID,gid=${OWNER_GID:-$OWNER_UID},umask=022"
have_fs() { grep -qw "$1" /proc/filesystems 2>/dev/null || modprobe "$1" 2>/dev/null; }
case "$FSTYPE" in
  ext2|ext3|ext4|xfs|btrfs|f2fs) TYPE=$FSTYPE ;;
  exfat|vfat) TYPE=$FSTYPE; OPTS=$OPTS$OWN
    have_fs "$FSTYPE" || die "this system cannot mount $FSTYPE (kernel module missing)" ;;
  ntfs)
    if have_fs ntfs3; then TYPE=ntfs3
    elif command -v ntfs-3g >/dev/null; then TYPE=ntfs-3g
    else die "this system cannot mount NTFS: install the ntfs-3g package and run this again"; fi
    OPTS=$OPTS$OWN ;;
  "") die "$DEV has no file system. This script never formats: prepare the drive yourself first" ;;
  crypto_LUKS|LVM2_member|zfs_member|linux_raid_member|swap)
    die "$DEV holds $FSTYPE, not a plain file system: open or import it with its own tools and mount the result as a folder" ;;
  *) die "file system $FSTYPE is not one this script knows how to mount safely" ;;
esac
[ -z "$RO" ] || OPTS=$OPTS,ro

LINE="$SPEC $DEST $TYPE $OPTS 0 0  # kmule"
if grep -qE "^[^#[:space:]]+[[:space:]]+$DEST[[:space:]]" /etc/fstab 2>/dev/null; then
  if grep -qxF "$LINE" /etc/fstab; then
    echo "/etc/fstab already has this drive at $DEST"
  else
    die "/etc/fstab already mounts something else at $DEST; remove that line or choose another folder"
  fi
else
  CUR=$(findmnt -rn -o TARGET -S "$DEV" 2>/dev/null | head -1 || true)
  [ -z "$CUR" ] || echo "Note: $DEV is mounted at $CUR now; it will also be mounted at $DEST."
  if [ ! -d "$DEST" ]; then
    run mkdir -p "$DEST"
  elif [ -n "$(ls -A "$DEST" 2>/dev/null)" ] && ! mountpoint -q "$DEST"; then
    die "$DEST is not empty: choose an empty or new folder for the drive"
  fi
  if ! mountpoint -q "$DEST" 2>/dev/null; then
    run chmod 0555 "$DEST"
    run chattr +i "$DEST" 2>/dev/null || echo "Note: $DEST could not be made immutable on this file system; it is read-only for users other than root."
  fi
  if [ -n "${DRY_RUN:-}" ]; then
    printf 'would add to /etc/fstab: %s\n' "$LINE"
  else
    cp -p /etc/fstab "/etc/fstab.kmule-backup"
    printf '%s\n' "$LINE" >> /etc/fstab
    command -v systemctl >/dev/null && [ -d /run/systemd/system ] && systemctl daemon-reload || true
  fi
fi
if mountpoint -q "$DEST" 2>/dev/null; then
  echo "$DEST is mounted already"
else
  run mount "$DEST" || die "the drive could not be mounted at $DEST; the line stays in /etc/fstab (a copy from before is /etc/fstab.kmule-backup)"
fi
[ -z "${DRY_RUN:-}" ] || { echo "Dry run: nothing was changed."; exit 0; }
echo "Drive $SPEC ($FSTYPE) is at $DEST, now and after each boot when it is plugged in."
