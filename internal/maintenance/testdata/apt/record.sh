#!/bin/bash
# Records real apt/dpkg output in a disposable Debian container, no network.
# Output goes to /out as NAME.stdout NAME.stderr NAME.rc
set -u
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
OUT=/out
mkdir -p "$OUT" /tmp/b /srv
CODENAME=$(. /etc/os-release; echo "$VERSION_CODENAME")
ARCH=$(dpkg --print-architecture)
VERSIONREL=$(cut -d. -f1 /etc/debian_version)
dpkg --add-architecture i386
rm -f /etc/apt/sources.list.d/* /etc/apt/sources.list

mkpkg() {
  local name=$1 ver=$2 arch=$3
  shift 3
  local d=/tmp/b/${name}_${ver}_${arch}
  rm -rf "$d"; mkdir -p "$d/DEBIAN"
  {
    echo "Package: $name"; echo "Version: $ver"; echo "Architecture: $arch"
    echo "Maintainer: fixture <fixture@example.invalid>"
    for l in "$@"; do echo "$l"; done
    echo "Description: fixture"
  } > "$d/DEBIAN/control"
  dpkg-deb --build --root-owner-group "$d" "/tmp/b/${name}_${ver}_${arch}.deb" >/dev/null
}

# publish REPODIR ORIGIN LABEL SUITE CODENAME VERSION debs...
publish() {
  local repo=$1 origin=$2 label=$3 suite=$4 code=$5 ver=$6
  shift 6
  rm -rf "$repo"; mkdir -p "$repo"; chmod 755 "$repo"
  : > "$repo/Packages"
  for deb in "$@"; do
    local base; base=$(basename "$deb")
    cp "$deb" "$repo/$base"
    dpkg-deb -f "$deb" >> "$repo/Packages"
    echo "Filename: ./$base" >> "$repo/Packages"
    echo "Size: $(stat -c %s "$deb")" >> "$repo/Packages"
    echo "SHA256: $(sha256sum "$deb" | cut -d' ' -f1)" >> "$repo/Packages"
    echo >> "$repo/Packages"
  done
  {
    echo "Origin: $origin"; echo "Label: $label"; echo "Suite: $suite"; echo "Codename: $code"
    [ -n "$ver" ] && echo "Version: $ver"
    echo "Date: Thu, 01 Jan 2026 00:00:00 UTC"
    echo "Architectures: all amd64 i386"
    echo "SHA256:"
    echo " $(sha256sum "$repo/Packages" | cut -d' ' -f1) $(stat -c %s "$repo/Packages") Packages"
  } > "$repo/Release"
}

rec() {
  local name=$1; shift
  "$@" > "$OUT/$name.stdout" 2> "$OUT/$name.stderr"
  echo $? > "$OUT/$name.rc"
}

HARD="-o Debug::NoLocking=true -o APT::Get::Fix-Broken=false -o APT::Get::allow-downgrades=false -o APT::Get::allow-remove-essential=false -o APT::Get::allow-change-held-packages=false -o APT::Get::AllowUnauthenticated=false -o APT::Get::AutomaticRemove=false"

# ---------- version 1 world, installed ----------
mkpkg sec-a 1 all
mkpkg plain-b 1 all
mkpkg both-d 1 all
mkpkg held-e 1 all
mkpkg zfs-dkms 1 all
mkpkg zfsutils-linux 1 all
mkpkg dep-user 1 all
mkpkg rm-old 1 all
mkpkg gone-pkg 1 all
mkpkg arch-chg 1 "$ARCH"
mkpkg ms 1 "$ARCH" "Multi-Arch: same"
mkpkg ms 1 i386 "Multi-Arch: same"
mkpkg auto-f 1 all
mkpkg zz-user 1 all "Depends: auto-f"
for d in sec-a_1_all plain-b_1_all both-d_1_all held-e_1_all zfs-dkms_1_all zfsutils-linux_1_all dep-user_1_all rm-old_1_all gone-pkg_1_all arch-chg_1_$ARCH ms_1_$ARCH ms_1_i386 auto-f_1_all zz-user_1_all; do
  dpkg -i --force-architecture "/tmp/b/$d.deb" >/dev/null 2>&1
done
apt-mark auto auto-f >/dev/null
rec v1_dpkgquery dpkg-query -W -f '${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n'
rec v1_dpkgquery_old dpkg-query -W -f '${Package}\t${Version}\t${db:Status-Status}\n'
cp /var/lib/apt/extended_states "$OUT/v1_extended_states" 2>/dev/null

# ---------- version 2 offers ----------
mkpkg sec-a 2 all
mkpkg plain-b 2 all
mkpkg both-d 2 all
mkpkg held-e 2 all
mkpkg zfs-dkms 2 all
mkpkg zfsutils-linux 2 all
mkpkg dep-user 2 all "Depends: newdep"
mkpkg newdep 1 all
mkpkg rm-old 2 all "Conflicts: gone-pkg"
mkpkg arch-chg 2 all "Provides: arch-chg-pkg"
mkpkg ms 2 "$ARCH" "Multi-Arch: same"
mkpkg ms 2 i386 "Multi-Arch: same"
mkpkg auto-f 2 all
mkpkg zz-user 1 all "Depends: auto-f"

M=/tmp/b
publish /srv/main Debian Debian stable "$CODENAME" "$VERSIONREL.8" \
  $M/plain-b_2_all.deb $M/both-d_2_all.deb $M/held-e_2_all.deb $M/zfs-dkms_2_all.deb $M/zfsutils-linux_2_all.deb \
  $M/dep-user_2_all.deb $M/newdep_1_all.deb $M/rm-old_2_all.deb $M/arch-chg_2_all.deb $M/ms_2_${ARCH}.deb $M/ms_2_i386.deb $M/auto-f_2_all.deb
publish /srv/sec Debian Debian-Security stable-security "$CODENAME-security" "$VERSIONREL" \
  $M/sec-a_2_all.deb $M/both-d_2_all.deb
cat > /etc/apt/sources.list.d/fix.list <<EOF
deb [trusted=yes] file:/srv/main ./
deb [trusted=yes] file:/srv/sec ./
EOF
rec update apt-get -o Acquire::Retries=0 -o APT::Update::Error-Mode=any update
rec indextargets apt-get indextargets 'Created-By: Packages'
rec indextargets_noopt apt-get -o Debug::NoLocking=true indextargets 'Created-By: Packages'
ls /var/lib/apt/lists > "$OUT/lists_ls.txt"
for f in /var/lib/apt/lists/*_Packages*; do
  /usr/lib/apt/apt-helper cat-file "$f" > "$OUT/catfile_$(basename "$f" | sed 's/[^A-Za-z0-9]/_/g').stdout" 2>/dev/null
done
rec aptversion apt-get --version
rec dpkgarch dpkg --print-architecture
rec audit_clean dpkg --audit
rec check_clean apt-get -o Debug::NoLocking=true -o APT::Get::Fix-Broken=false check

# ---------- F: clean world ----------
rec F_clean apt-get -s $HARD dist-upgrade
rec F_clean_quiet2 apt-get -s $HARD -o quiet=2 dist-upgrade
rec F_clean_ov30 apt-get -s $HARD -o APT::Output-Version=30 dist-upgrade
rec F_clean_ov30_quiet2 apt-get -s $HARD -o APT::Output-Version=30 -o quiet=2 dist-upgrade
rec F_clean_nonosim_noremove apt-get -s $HARD --no-remove dist-upgrade

# ---------- P ----------
rec P_sec_plain apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- sec-a plain-b
rec P_dep_user apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- dep-user
rec P_arch_chg apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- arch-chg
rec P_ms_i386_only apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- ms:i386
rec P_ms_both apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- ms ms:i386
rec P_rm_old apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- rm-old
rec P_unknown apt-get -s $HARD --only-upgrade --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- not-a-pkg.x
rec P_trivial apt-get -s $HARD --trivial-only --only-upgrade --no-remove --no-install-recommends -o APT::Cmd::Pattern-Only=true install -- dep-user

# ---------- held ----------
apt-mark hold held-e zfs-dkms >/dev/null
rec showhold apt-mark showhold
rec v1_dpkgquery_held dpkg-query -W -f '${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n'
rec F_held apt-get -s $HARD dist-upgrade
rec F_held_quiet2 apt-get -s $HARD -o quiet=2 dist-upgrade
rec F_held_ov30 apt-get -s $HARD -o APT::Output-Version=30 dist-upgrade
rec F_held_ov30_quiet2 apt-get -s $HARD -o APT::Output-Version=30 -o quiet=2 dist-upgrade
apt-mark unhold held-e zfs-dkms >/dev/null

# ---------- journal ----------
mkdir -p /var/lib/dpkg/updates
echo 000 > /var/lib/dpkg/updates/0001
rec F_journal apt-get -s $HARD dist-upgrade
rec F_journal_ordinary apt-get -s dist-upgrade
rec check_journal apt-get -o Debug::NoLocking=true -o APT::Get::Fix-Broken=false check
rec check_journal_ordinary apt-get check
rec audit_journal dpkg --audit
rm -f /var/lib/dpkg/updates/0001

# ---------- unmet dependency, half-configured ----------
mkpkg unmet 1 all "Depends: nothere-pkg"
dpkg -i --force-depends /tmp/b/unmet_1_all.deb >/dev/null 2>&1
rec F_unmet apt-get -s $HARD dist-upgrade
rec F_unmet_ov30 apt-get -s $HARD -o APT::Output-Version=30 dist-upgrade
rec F_unmet_fixbroken_true apt-get -s -o Debug::NoLocking=true -o APT::Get::Fix-Broken=true dist-upgrade
rec check_unmet apt-get -o Debug::NoLocking=true -o APT::Get::Fix-Broken=false check
rec audit_unmet dpkg --audit
rec v1_dpkgquery_unmet dpkg-query -W -f '${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n'
dpkg --purge --force-depends unmet >/dev/null 2>&1

# half-configured
mkpkg halfcfg 1 all
d=/tmp/b/halfcfg_1_all; printf '#!/bin/sh\nexit 1\n' > $d/DEBIAN/postinst; chmod 755 $d/DEBIAN/postinst
dpkg-deb --build --root-owner-group $d /tmp/b/halfcfg_1_all.deb >/dev/null
dpkg -i /tmp/b/halfcfg_1_all.deb >/dev/null 2>&1
rec audit_half dpkg --audit
rec v1_dpkgquery_half dpkg-query -W -f '${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n'
rec F_half apt-get -s $HARD dist-upgrade
dpkg --purge --force-all halfcfg >/dev/null 2>&1

# ---------- after real install of sec-a plain-b (marks, X6) ----------
cp /var/lib/apt/extended_states "$OUT/v2pre_extended_states" 2>/dev/null
rec I_install apt-get -y --trivial-only --only-upgrade --no-remove --no-install-recommends $HARD -o APT::Cmd::Pattern-Only=true -o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confdef -o Acquire::Retries=0 install -- auto-f zz-user
rec F_after apt-get -s $HARD dist-upgrade
rec I_install_auto apt-get -y --only-upgrade --no-remove --no-install-recommends $HARD -o APT::Cmd::Pattern-Only=true -o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confdef -o Acquire::Retries=0 install -- auto-f
cp /var/lib/apt/extended_states "$OUT/v2post_extended_states" 2>/dev/null
rec v2_dpkgquery dpkg-query -W -f '${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n'
rec showauto apt-mark showauto
echo done
