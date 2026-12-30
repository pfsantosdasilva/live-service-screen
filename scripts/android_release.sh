#!/bin/sh
# Creates the signing key of the Android apps and builds their release APKs.
# The password goes to keytool and Gradle only through the environment: never
# in arguments or a file.
set -eu
cd "$(dirname "$0")/.."

usage() { echo "usage: scripts/android_release.sh new-key|build" >&2; exit 2; }
die() { echo "$*" >&2; exit 1; }

[ $# -eq 1 ] || usage
case $1 in
  new-key | build) ;;
  *) usage ;;
esac
[ -t 0 ] || die "run this in a terminal"

keystore=${IDPB_KEYSTORE:-$HOME/.idpb/idpb-release.jks}
# Gradle would read a relative path from the folder of each app.
case $keystore in
  /*) ;;
  *) keystore=$PWD/$keystore ;;
esac
alias=idpb

JAVA_HOME=${JAVA_HOME:-$(javac=$(command -v javac) && readlink -f "$javac" | sed 's,/bin/javac$,,')}
[ -x "$JAVA_HOME/bin/keytool" ] || die "no JDK found: install one or set JAVA_HOME"
ANDROID_HOME=${ANDROID_HOME:-$HOME/Android/Sdk}
export JAVA_HOME ANDROID_HOME
PATH=$JAVA_HOME/bin:$PATH

# An exported variable of this name would stay exported with the password.
unset password repeat

settings=$(stty -g)
trap 'stty "$settings"' EXIT
trap 'exit 1' HUP INT TERM

ask() {
  stty -echo
  printf '%s: ' "$1" >&2
  IFS= read -r answer
  printf '\n' >&2
  stty "$settings"
}

remind() {
  echo
  echo "Back up $keystore and its password, in a safe place outside this computer."
  echo "Without both of them the installed apps can never be updated."
}

new_key() {
  if [ -e "$keystore" ] || [ -L "$keystore" ]; then
    die "$keystore already exists; nothing changed"
  fi
  folder=$(dirname "$keystore")
  umask 077
  mkdir -p "$folder"
  # Not changed here: it may be a folder that is shared on purpose.
  open_to_others=$(find "$folder/." -prune \( -perm -040 -o -perm -020 -o -perm -010 \
    -o -perm -004 -o -perm -002 -o -perm -001 \))
  [ -z "$open_to_others" ] || die "others can open $folder; run: chmod 700 $folder"

  ask "New password for the keystore (12 characters or more)"
  password=$answer
  [ ${#password} -ge 12 ] || die "the password is too short; nothing changed"
  ask "Repeat it"
  [ "$password" = "$answer" ] || die "the passwords are different; nothing changed"

  IDPB_KEYSTORE_PASSWORD=$password keytool -genkeypair -storetype PKCS12 -keystore "$keystore" \
    -alias "$alias" -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=IDPB Padre Paraiso" \
    -storepass:env IDPB_KEYSTORE_PASSWORD
  chmod 600 "$keystore"
  echo "created $keystore"
  remind
}

build() {
  [ -f "$keystore" ] || die "no keystore at $keystore; create it with: scripts/android_release.sh new-key"
  changes=$(git status --porcelain -- android) || die "git could not check android/"
  [ -z "$changes" ] || die "android/ has uncommitted changes; commit them first:
$changes"
  tools=$(find "$ANDROID_HOME/build-tools" -mindepth 1 -maxdepth 1 -type d | sort -V | tail -n 1)
  if [ ! -x "$tools/apksigner" ] || [ ! -x "$tools/aapt2" ]; then
    die "no Android build-tools in $ANDROID_HOME; set ANDROID_HOME"
  fi

  ask "Keystore password"
  password=$answer
  unset answer
  # A wrong password fails here and not after minutes of building.
  IDPB_KEYSTORE_PASSWORD=$password keytool -list -keystore "$keystore" -alias "$alias" \
    -storepass:env IDPB_KEYSTORE_PASSWORD >/dev/null || die "cannot open the keystore"

  # Nothing from an earlier build can be taken for the result of this one.
  rm -rf android/culto/build/outputs/apk/release android/controle/build/outputs/apk/release
  rm -f dist/culto.apk dist/controle.apk

  # No daemon keeps the password in memory afterwards, and no configuration
  # cache writes it to disk.
  (
    cd android
    IDPB_KEYSTORE=$keystore IDPB_KEY_ALIAS=$alias \
      IDPB_KEYSTORE_PASSWORD=$password IDPB_KEY_PASSWORD=$password \
      ./gradlew --no-daemon --no-configuration-cache assembleRelease
  )
  unset password

  mkdir -p dist
  for app in culto controle; do
    apk=android/$app/build/outputs/apk/release/$app-release.apk
    [ -f "$apk" ] || die "Gradle made no signed APK for $app"
    certificates=$("$tools/apksigner" verify --print-certs "$apk") || die "the signature of $apk does not verify"
    cp "$apk" "dist/$app.apk"
    version=$("$tools/aapt2" dump badging "$apk" | sed -n "s/^package:.* versionName='\([^']*\)'.*/\1/p")
    echo
    echo "file:               dist/$app.apk"
    echo "size:               $(wc -c <"dist/$app.apk") bytes"
    echo "versionName:        $version"
    echo "SHA-256 (file):     $(sha256sum "dist/$app.apk" | cut -d ' ' -f 1)"
    echo "SHA-256 (certificate): $(printf '%s\n' "$certificates" | sed -n 's/.*certificate SHA-256 digest: //p' | head -n 1)"
  done
  remind
}

case $1 in
  new-key) new_key ;;
  build) build ;;
esac
