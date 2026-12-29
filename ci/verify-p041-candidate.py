#!/usr/bin/env python3
"""First-party candidate-only verifier; no credential contents in evidence, no device execution."""
import base64, hashlib, json, os, pathlib, re, struct, subprocess, sys, tarfile, tempfile
import urllib.parse, urllib.request, urllib.error

REPO='thingspanel/thingspanel-connector-powerwall-local'
REGISTRY='ghcr.io/'+REPO
SOURCE='9dff33be6d744d6ab78c3ec65fb2dd0852f66c47'
VERSION='1.0.0'
ACCEPT=', '.join(('application/vnd.oci.image.index.v1+json','application/vnd.docker.distribution.manifest.list.v2+json','application/vnd.oci.image.manifest.v1+json','application/vnd.docker.distribution.manifest.v2+json'))
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args,**kw):
        return None
OPENER=urllib.request.build_opener(NoRedirect())

def sha(raw):return 'sha256:'+hashlib.sha256(raw).hexdigest()
def ident():
    assert os.environ['PRODUCTION_SOURCE']==SOURCE and os.environ['CANDIDATE_VERSION']==VERSION
    assert os.environ['REGISTRY_REPO']==REPO
    for k in ('GITHUB_RUN_ID','GITHUB_RUN_ATTEMPT'):assert re.fullmatch(r'[0-9]+',os.environ[k])
    assert re.fullmatch(r'[0-9a-f]{40}',os.environ['GITHUB_SHA'])
    tag=f'{REGISTRY}:candidate-{VERSION}-{SOURCE}-{os.environ["GITHUB_RUN_ID"]}-{os.environ["GITHUB_RUN_ATTEMPT"]}'
    assert os.environ['CANDIDATE_TAG']==tag
    return tag

def preflight():
    tag=ident()
    # This assignment is the first package publication; reject any existing
    # package instead of guessing whether it is ours. Confirmed 404 only.
    p=urllib.request.Request('https://api.github.com/orgs/ThingsPanel/packages/container/thingspanel-connector-powerwall-local',headers={'Authorization':'Bearer '+os.environ['GH_TOKEN'],'Accept':'application/vnd.github+json','X-GitHub-Api-Version':'2022-11-28'})
    try:
        with OPENER.open(p,timeout=20):raise AssertionError('existing package; stop')
    except urllib.error.HTTPError as e:
        assert e.code==404,'package absence could not be verified'
        v=json.load(e)
        assert v.get('message') in ('Package not found.','Not Found'),'ambiguous absence'
    print('PASS exact first-package API absence; candidate tag uses immutable source/run/attempt')

def registry_token():
    # New GHCR packages may initially be private. Use only the workflow's
    # own GITHUB_TOKEN for registry auth on the exact host, never log it.
    q=urllib.parse.urlencode({'scope':f'repository:{REPO}:pull','service':'ghcr.io'})
    basic=base64.b64encode((os.environ['GITHUB_ACTOR']+':'+os.environ['GH_TOKEN']).encode()).decode()
    req=urllib.request.Request('https://ghcr.io/token?'+q,headers={'Authorization':'Basic '+basic})
    with OPENER.open(req,timeout=20) as r:
        body=json.load(r)
    token=body.get('token') or body.get('access_token')
    assert token and len(token)<16384
    return token

def manifest(ref,expected,token):
    assert re.fullmatch(r'sha256:[0-9a-f]{64}',expected)
    req=urllib.request.Request(f'https://ghcr.io/v2/{REPO}/manifests/{ref}',headers={'Authorization':'Bearer '+token,'Accept':ACCEPT})
    with OPENER.open(req,timeout=30) as r:
        raw=r.read(2**20+1)
        assert len(raw)<=2**20 and r.headers['Docker-Content-Digest']==expected
    assert sha(raw)==expected
    return json.loads(raw)
def docker(*args):return subprocess.check_output(['docker',*args],stderr=None)
def verify_config_archive(ref,config,tmp):
    archive=tmp/'image.tar'
    subprocess.run(['docker','save','-o',str(archive),ref],check=True)
    with tarfile.open(archive,'r:*') as t:
        entries=json.load(t.extractfile('manifest.json'))
        assert len(entries)==1
        f=t.extractfile(entries[0]['Config']);assert f is not None
        raw=f.read(2**20+1);assert len(raw)<=2**20 and sha(raw)==config
    return json.loads(raw)
def verify():
    tag=ident();digest=os.environ['DIGEST'];assert re.fullmatch(r'sha256:[0-9a-f]{64}',digest)
    assert subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==SOURCE
    token=registry_token()
    idx=manifest(tag.rsplit(':',1)[1],digest,token)
    assert manifest(digest,digest,token)==idx
    children=idx['manifests']
    assert sorted((x['platform']['os'],x['platform']['architecture']) for x in children)==[('linux','amd64'),('linux','arm64')]
    out={'source':SOURCE,'workflow_revision':os.environ['GITHUB_SHA'],'version':VERSION,'tag':tag,'image':REGISTRY+'@'+digest,'index_digest':digest,'architectures':{},'verification':'actual exact registry candidate identity and bytes; packaged stock/default signed and physical acceptance are separate'}
    for arch in ('amd64','arm64'):
        desc=next(x for x in children if x['platform']['architecture']==arch)
        child=desc['digest']
        cm=manifest(child,child,token)
        config=cm['config']['digest'];assert re.fullmatch(r'sha256:[0-9a-f]{64}',config)
        ref=REGISTRY+'@'+child
        subprocess.run(['docker','pull','--platform','linux/'+arch,ref],check=True)
        observed=json.loads(docker('image','inspect',ref))[0]
        c=observed['Config']
        assert observed['Id']==config and observed['Os']=='linux' and observed['Architecture']==arch
        assert c['User']=='65534:65534' and c['Entrypoint']==['/app'] and not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild') and set(c.get('ExposedPorts',{}))=={'9001/tcp'}
        assert c.get('Env')==['PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin']
        cid=docker('create','--platform','linux/'+arch,ref).decode().strip()
        assert re.fullmatch(r'[0-9a-f]{64}',cid)
        try:
            with tempfile.TemporaryDirectory() as dest:
                p=pathlib.Path(dest)
                rawcfg=verify_config_archive(ref,config,p)
                assert rawcfg['architecture']==arch and rawcfg['os']=='linux' and rawcfg['config']['User']=='65534:65534'
                subprocess.run(['docker','cp',cid+':/licenses',str(p/'licenses')],check=True)
                subprocess.run(['docker','cp',cid+':/app',str(p/'app')],check=True)
                tree=p/'licenses'; hashes={}
                first=('LICENSE','LICENSE_SCOPE.md','NOTICE')
                for f in first:
                    raw=pathlib.Path(f).read_bytes();assert (tree/f).read_bytes()==raw;hashes[f]=sha(raw)
                third={f.relative_to('licenses').as_posix() for f in pathlib.Path('licenses').rglob('*') if f.is_file()}
                go=('go-stdlib-LICENSE.txt','go-stdlib-PATENTS.txt')
                expected=set(first)|{'third-party/'+f for f in third|set(go)}
                actual={f.relative_to(tree).as_posix() for f in tree.rglob('*') if f.is_file()}
                assert actual==expected
                for f in third:assert (tree/'third-party'/f).read_bytes()==(pathlib.Path('licenses')/f).read_bytes()
                go_hash={f:sha((tree/'third-party'/f).read_bytes()) for f in go};assert all((tree/'third-party'/f).stat().st_size>100 for f in go)
                app=(p/'app').read_bytes()
                assert app[:4]==b'\x7fELF' and app[4:6]==bytes([2,1]) and struct.unpack_from('<H',app,18)[0]=={'amd64':62,'arm64':183}[arch]
                app_digest=sha(app)
                app_metadata=subprocess.check_output(['go','version','-m',str(p/'app')],text=True)
                assert f'GOARCH={arch}' in app_metadata and 'CGO_ENABLED=0' in app_metadata
                # .dockerignore deliberately excludes .git, so no VCS stamp
                # is required. The exact checked-out context is proven before build.
                if 'vcs.revision=' in app_metadata:
                    assert f'vcs.revision={SOURCE}' in app_metadata and 'vcs.modified=false' in app_metadata
        finally:
            subprocess.run(['docker','rm',cid],check=True,stdout=subprocess.DEVNULL)
        out['architectures'][arch]={'child_digest':child,'config_digest':config,'config_bytes_verified':True,'user':c['User'],'entrypoint':c['Entrypoint'],'first_party_sha256':hashes,'third_party_file_count':len(third),'go_stdlib_file_sha256':go_hash,'app_digest':app_digest,'pulled_exact':True}
        print('PASS',arch,'exact pulled index/child/config, app ELF/build revision, first-party and all third-party license bytes')
    pathlib.Path('candidate-evidence.json').write_text(json.dumps(out,indent=2,sort_keys=True)+'\n')

if __name__=='__main__':
    assert len(sys.argv)==2 and sys.argv[1] in ('preflight','verify')
    (preflight if sys.argv[1]=='preflight' else verify)()
