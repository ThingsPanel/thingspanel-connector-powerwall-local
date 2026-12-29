#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
# Do not run on a workstation. This job uses a disposable GitHub-hosted runner.
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_OS:-}" == Linux && "${RUNNER_ARCH:-}" == X64 ]]
[[ "$(id -u)" == 0 ]]
[[ "$TP819_PROJECT" =~ ^tp819-ci-[0-9]+-[0-9]+$ ]]
[[ "$TP819_LAB_DIR" == "$RUNNER_TEMP/$TP819_PROJECT/stack" && "$TP819_EVIDENCE" == "$RUNNER_TEMP/$TP819_PROJECT/evidence" ]]
REPO=$(pwd -P)
CI="$REPO/ci/v1410"
BASE=$(dirname "$TP819_LAB_DIR")
mkdir -m 700 -p "$TP819_LAB_DIR" "$TP819_EVIDENCE" "$BASE/private"
# Only fixed stage statements and validated identifiers reach the uploaded artifact.
E="$TP819_EVIDENCE/acceptance.txt"
: > "$E"
STAGE=initialization
note(){ printf '%s\n' "$*" | tee -a "$E"; }
step(){ STAGE="$1"; shift; note "START $STAGE"; "$@" > "$BASE/private/$STAGE.log" 2>&1; note "PASS $STAGE"; }
finish(){
  rc=$?; set +e
  if ((rc)); then note "FAIL $STAGE exit=$rc (private logs withheld; no later acceptance gates claimed)"; fi
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    if [[ "$STAGE" == start-official-stack ]]; then
      (cd "$TP819_LAB_DIR" && python3 - <<'PYDIAG'
import subprocess,re
# Classify only fixed error categories. Do not echo log lines or payloads.
for service in ('broker-owner','notification-core','notification-smtp','notification-gateway','encore-api','backend','mosquitto','thingsvis-studio'):
 p=subprocess.run(['docker','compose','logs','--no-color','--tail','100',service],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True,timeout=12)
 for category,pattern in [('file-permission-denied',r'permission denied|operation not permitted'),('file-missing',r'no such file or directory'),('db-auth-failure',r'password authentication failed'),('connection-refused',r'connection refused'),('tls-error',r'x509:|tls:')]:
  if re.search(pattern,p.stdout,re.I): print(f'DIAG {service} {category}')
PYDIAG
      ) 2>/dev/null >> "$E" || true
    fi
    (cd "$TP819_LAB_DIR" && docker compose ps --format '{{.Service}} {{.State}} {{.Health}}') 2>/dev/null >> "$E"
  fi
  # Runner is ephemeral; stopping only this uniquely named disposable stack.
  docker rm -f "$TP819_PROJECT-simulator" > /dev/null 2>&1 || true
  docker rm -f "tp-agent-$TP819_PROJECT" > /dev/null 2>&1 || true
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    (cd "$TP819_LAB_DIR" && docker compose down --volumes --remove-orphans) > /dev/null 2>&1 || true
  fi
  rm -rf -- "$BASE/private" "$TP819_LAB_DIR"
  exit "$rc"
}
trap finish EXIT
note "P041 exact packaged platform acceptance: Linux x86_64 GitHub-hosted Docker Engine, no registry/market publication, synthetic fixtures only"
note "source $(git rev-parse HEAD)"
note "installer v1.4.10 commit a2c8b50b8caea78b704056494ee2a0445151c03b (frontend 1.4.10; backend/encore/broker 1.4.9)"
# codeload gzip bytes can differ across regions; verify the actual immutable Git
# object and release tag, then archive just the verified tree.
STAGE=release-source
git init -q "$BASE/private/installer-source"
git -C "$BASE/private/installer-source" remote add origin https://github.com/ThingsPanel/thingspanel-installer.git
step fetch-official-release git -C "$BASE/private/installer-source" fetch --depth=1 origin refs/tags/v1.4.10
STAGE=release-commit
actual=$(git -C "$BASE/private/installer-source" rev-parse 'FETCH_HEAD^{commit}')
[[ "$actual" == 'a2c8b50b8caea78b704056494ee2a0445151c03b' ]]
git -C "$BASE/private/installer-source" archive --format=tar "$actual" | tar -xf - -C "$TP819_LAB_DIR"
note "PASS pinned release tag/commit $actual"
cd "$TP819_LAB_DIR"
step prepare-isolated-stack python3 "$CI/prepare_stack.py" "$PWD"
step native-prepare python3 config/native/prepare.py
# Rendered Compose includes credentials, never write it into evidence.
STAGE=compose-isolation
python3 - <<'PY' > "$BASE/private/compose-isolation.log" 2>&1
import json,subprocess
x=json.loads(subprocess.check_output(['docker','compose','config','--format','json']))
assert not x['services']['postgres'].get('ports') and not x['services']['redis'].get('ports')
for service in x['services'].values():
 for p in service.get('ports',[]): assert p.get('host_ip')=='127.0.0.1'
assert x['networks']['thingspanel_network']['ipam']['config'][0]['subnet']=='172.31.219.0/24'
PY
note 'PASS Compose isolation (loopback only; private DB/Redis/network)'
STAGE=native-private-file-ownership
python3 - <<'PYOWN' > "$BASE/private/native-private-file-ownership.log" 2>&1
import pathlib, stat
root=pathlib.Path('config/native')
b=root/'broker'
s=b.stat()
assert s.st_uid==0 and s.st_gid==1883 and stat.S_IMODE(s.st_mode)==0o750
for name in ('owner.pem','plugin-token','services.json','owner-tokens.json'):
 s=(b/name).stat()
 assert (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))==(1883,1883,0o440), name
for p in [*root.glob('notification-*.pem'),root/'internal.key']:
 s=p.stat()
 assert s.st_uid==0 and stat.S_IMODE(s.st_mode)==0o600,p.name
PYOWN
note 'PASS native Linux private file ownership (broker 1883:1883; root-only notification identities)'
step pull-official-images docker compose pull
step native-bootstrap python3 config/native/prepare.py --bootstrap
step start-official-stack docker compose up -d --pull never --wait --wait-timeout 360
step verify-official-platform python3 config/native/prepare.py --verify
STAGE=platform-version
python3 - <<'PY' > "$BASE/private/platform-version.log" 2>&1
import json,urllib.request
p='http://127.0.0.1:58140'
op=urllib.request.build_opener(urllib.request.ProxyHandler({}))
with op.open(p+'/api/v1/sys_version',timeout=15) as r: v=json.load(r)
assert v.get('data',v).get('version')=='v1.4.9'
with op.open(p+'/automation-core/v1/health',timeout=15) as r: h=json.load(r)
assert h['status']=='ok' and h['database']=='ok'
PY
note 'PASS actual platform Web/native APIs, scheduler, notification authentication, backend API v1.4.9'
# Validate the exact official AMD64 Agent binary against the signed release catalog, not a patched candidate.
mkdir -m 700 "$BASE/private/trust" "$BASE/private/catalog"
STAGE=official-agent-verification
python3 - <<'PY' > "$BASE/private/trust-material.log" 2>&1
import pathlib,sys
sys.path.insert(0,str(pathlib.Path('config/native').resolve()))
import update
p=pathlib.Path('../private/trust/official.pem').resolve(); p.write_bytes(update.PLUGIN_TRUST_PEM)
PY
OFFICIAL_CATALOG="$PWD/plugins/connectors/catalog-linux-amd64.json"
step official-signed-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/official.pem" --catalog "$OFFICIAL_CATALOG"
STAGE=official-catalog-pin
python3 - "$OFFICIAL_CATALOG" <<'PY' > "$BASE/private/catalog-pin.log" 2>&1
import json,sys
c=json.load(open(sys.argv[1])); assert c['release_tag']=='plugin-connectors-v1.0.2' and c['target_platform']=='linux/amd64'
assert c['agent_sha256']=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
PY
step official-agent-download curl --proto '=https' --tlsv1.2 -fLsS --retry 3 --max-time 180 'https://github.com/ThingsPanel/thingspanel-installer/releases/download/plugin-connectors-v1.0.2/tp-agent-linux-amd64' -o "$BASE/private/tp-agent-linux-amd64"
STAGE=official-agent-checksum
printf '%s  %s\n' 'baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656' "$BASE/private/tp-agent-linux-amd64" | sha256sum -c --status
chmod 700 "$BASE/private/tp-agent-linux-amd64"
note 'PASS official unmodified linux/amd64 Agent SHA256 baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656 (release plugin-connectors-v1.0.2; architecture-specific binary, no embedded VCS revision)'
# Pull only the independently reviewed existing immutable production candidate;
# no rebuild, no CA overlay, no alternate tag, no fallback.
[[ "$P041_CANDIDATE_REF" == ghcr.io/thingspanel/thingspanel-connector-powerwall-local@sha256:f6cddb719ca50a47632498d274d9bd4843caa8ceeb21f4a5cfce7b3fa94b25ab ]]
[[ "$P041_CANDIDATE_CONFIG" == sha256:84d4fd9abb14518c0d18d63bc1858b587f447d1db6698cd83aecd302e364e0c5 ]]
[[ "$P041_CANDIDATE_APP" == sha256:b589f4acfbace61a36e0340828781dc171106f9e781798410e8b8207415b5504 ]]
step pull-exact-candidate docker pull --platform linux/amd64 "$P041_CANDIDATE_REF"
STAGE=image-policy
IMAGE=$(docker image inspect "$P041_CANDIDATE_REF" --format '{{.Id}}')
[[ "$IMAGE" == "$P041_CANDIDATE_CONFIG" ]]
python3 - "$P041_CANDIDATE_REF" "$REPO" "$BASE/private" <<'PYIMAGE' > "$BASE/private/image-policy.log" 2>&1
import hashlib,json,subprocess,sys,pathlib
ref,repo,private=sys.argv[1:]
x=json.loads(subprocess.check_output(['docker','image','inspect',ref]))[0]
assert x['Os']=='linux' and x['Architecture']=='amd64'
c=x['Config']
assert c['User']=='65534:65534' and c['Entrypoint']==['/app'] and not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild') and set(c.get('ExposedPorts',{}))=={'9001/tcp'}
cid=subprocess.check_output(['docker','create','--platform','linux/amd64',ref],text=True).strip()
p=pathlib.Path(private)/'candidate-bytecheck';p.mkdir()
try:
 subprocess.run(['docker','cp',cid+':/app',str(p/'app')],check=True)
 subprocess.run(['docker','cp',cid+':/licenses',str(p/'licenses')],check=True)
 def sha(path):return hashlib.sha256(path.read_bytes()).hexdigest()
 assert sha(p/'app')=='b589f4acfbace61a36e0340828781dc171106f9e781798410e8b8207415b5504'
 for name,digest in {'LICENSE':'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30','LICENSE_SCOPE.md':'f1e6a49b89b4a5dd4cce4725785e7062cc316dce80d1ffec4dca29036a3fe4be','NOTICE':'21c0b9293ce9f754282adeb39a081e02b7f1fc7158e6a74f5331a934fe26e700'}.items():
  assert sha(p/'licenses'/name)==digest and (p/'licenses'/name).read_bytes()==(pathlib.Path(repo)/name).read_bytes()
 assert sha(p/'licenses/third-party/go-stdlib-LICENSE.txt')=='2d36597f7117c38b006835ae7f537487207d8ec407aa9d9980794b2030cbc067'
 assert sha(p/'licenses/third-party/go-stdlib-PATENTS.txt')=='96f408bfae65bf137fc2525d3ecb030271c50c1e90799f87abf8846d8dd505cc'
 for src in (pathlib.Path(repo)/'licenses').rglob('*'):
  if src.is_file():assert (p/'licenses/third-party'/src.relative_to(pathlib.Path(repo)/'licenses')).read_bytes()==src.read_bytes()
finally:subprocess.run(['docker','rm',cid],check=True,stdout=subprocess.DEVNULL)
PYIMAGE
note "PASS immutable candidate $P041_CANDIDATE_REF exact config $IMAGE and /app $P041_CANDIDATE_APP linux/amd64; rootless policy and source/toolchain license bytes; no image rebuild or CA overlay"
# Signed operator catalog with a unique key for this disposable runner only.
step lab-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/trust/lab-only-key.pem"
step lab-public-root openssl pkey -in "$BASE/private/trust/lab-only-key.pem" -pubout -out "$BASE/private/trust/lab-only-root.pem"
python3 - "$CI/catalog-entry.json" "$BASE/private/catalog-entry.json" "$IMAGE" <<'PY'
import json,sys
p=json.load(open(sys.argv[1])); p['image_id']=sys.argv[3]; json.dump(p,open(sys.argv[2],'w'))
PY
step lab-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/trust/lab-only-key.pem" --out "$BASE/private/catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/catalog-entry.json"
step lab-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/lab-only-root.pem" --catalog "$BASE/private/catalog/plugin-catalog.json"
# Simulator has no exposed port; P041's egress allowlist is this one /32 fixture.
step build-simulator env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$REPO" build -trimpath -o "$BASE/private/simulator" ./ci/v1410
# Container runs nonroot, so make only binary and synthetic fixture directory readable. Mount the binary itself, not private root.
chmod 755 "$BASE/private/simulator"
# Generate disposable, independently trusted test CA and a leaf with the exact fixture IP SAN.
mkdir -m 755 "$BASE/private/tls-fixture"
STEP="$BASE/private/tls-fixture"
step fixture-ca openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=TP819-isolated-test-CA -keyout "$BASE/private/fixture-ca.key" -out "$BASE/private/fixture-ca.pem" -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
step fixture-key openssl req -new -newkey rsa:2048 -nodes -subj /CN=tp819-fixture -keyout "$STEP/key.pem" -out "$BASE/private/fixture.csr"
printf 'subjectAltName=IP:172.31.219.240\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' > "$BASE/private/fixture.ext"
step fixture-cert openssl x509 -req -in "$BASE/private/fixture.csr" -CA "$BASE/private/fixture-ca.pem" -CAkey "$BASE/private/fixture-ca.key" -CAcreateserial -days 2 -extfile "$BASE/private/fixture.ext" -out "$STEP/cert.pem"
openssl x509 -in "$BASE/private/fixture-ca.pem" -outform DER | base64 -w0 > "$BASE/private/operator-ca.b64"
chmod 0444 "$STEP/key.pem" "$STEP/cert.pem"
printf normal > "$STEP/mode"
chmod 0444 "$STEP/mode"
step fixture-chain openssl verify -CAfile "$BASE/private/fixture-ca.pem" -verify_ip 172.31.219.240 "$STEP/cert.pem"
step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" --mount "type=bind,source=$BASE/private/tls-fixture,target=/fixture,readonly" --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
step start-official-agent python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/catalog/plugin-catalog.json" --trust-root "$BASE/private/trust/lab-only-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
STAGE=actual-install
# Capture only fixed, non-secret install fields even on a failing activation.
set +e
python3 "$CI/lab_install_p041.py" > "$BASE/private/install.log" 2>&1
install_rc=$?
set -e
python3 "$CI/install_evidence.py" "$BASE/private/install.log" >> "$E"
python3 "$CI/activation_evidence.py" >> "$E"
if ((install_rc)); then exit "$install_rc"; fi
note 'PASS official API install state enabled; not merely a health probe'
note 'PASS missing required operator config pending, invalid CIDR /0 and multiline secret rejected, CA secret not exposed in install API'
step actual-image-policy python3 "$CI/verify_running_policy.py" "$IMAGE"
note 'PASS official runtime exact image nonroot/read-only/cap-drop, 10s, explicit CIDR and resolved operator CA secret'
step actual-tenant-discovery-bind python3 "$CI/p041_bind.py"
step refresh-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
STAGE=actual-readback-unbind
set +e
python3 "$CI/readback.py" > "$BASE/private/readback.log" 2>&1
readback_rc=$?
set -e
# Accept only the exact, fixed test-gate lines; no raw API payloads or tracebacks.
grep -E '^(PASS|FAIL_GATE) (GRID|PV|BATTERY|ZERO) (bound device discovery|exact current values through tenant API|exact history data through tenant API|online through tenant API|unbound device discovery|updated credential recovery|terminal authorization denial and offline|isolated unaffected customer remains online)$' "$BASE/private/readback.log" >> "$E" || true
grep -E '^PASS (cross-tenant telemetry denied|terminal authorization stops fixture login retry|normal tenant credential update recovers rejected connection)$' "$BASE/private/readback.log" >> "$E" || true
if ((readback_rc)); then exit "$readback_rc"; fi
note 'PASS actual-readback-unbind'
note 'PASS four Powerwall fixture roles: real tenant discovery and device binding, current & history data, online status, unbind verified'
note 'PASS EXACT PACKAGED PLATFORM ACCEPTANCE (synthetic-device test); original candidate image with normal installed CA secret, no CA derivative; physical hardware and formal signed default release NOT tested'
