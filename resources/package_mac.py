"""Create an ad-hoc signed universal app and retain executable bits in the zip."""
from pathlib import Path
import datetime, hashlib, plistlib, shutil, struct, sys, zipfile
import apple_platform as ap
src=Path(__file__).resolve().parents[1]
build=Path(sys.argv[1]).resolve()
destination=Path(sys.argv[2]).resolve()
app=build/'LinkDesk.app'
contents=app/'Contents'
exe=contents/'MacOS'/'LinkDesk'
res=contents/'Resources'
exe.parent.mkdir(parents=True,exist_ok=True)
res.mkdir(parents=True,exist_ok=True)
identifier='local.linkdesk.receiver'
data=dict(
    CFBundleDevelopmentRegion='zh_CN',
    CFBundleDisplayName='LinkDesk',
    CFBundleName='LinkDesk',CFBundleExecutable='LinkDesk',
    CFBundleIdentifier=identifier,CFBundleIconFile='linkdesk.icns',
    CFBundleInfoDictionaryVersion='6.0',CFBundlePackageType='APPL',
    CFBundleShortVersionString='2.3.0',CFBundleVersion='5',
    LSMinimumSystemVersion='12.0',NSHighResolutionCapable=True,
    NSPrincipalClass='NSApplication',
    NSLocalNetworkUsageDescription='让局域网中的 Windows 电脑查找并连接这台 Mac。',
    NSDesktopFolderUsageDescription='在你确认后，将跨屏拖入的文件副本保存到桌面。',
    NSDownloadsFolderUsageDescription='在你确认后，将收到的文件保存到下载文件夹里的 LinkDesk 目录。',
    NSAccessibilityUsageDescription='在你核对数字并确认配对后，将来自 Windows 的键鼠操作送到这台 Mac。')
(contents/'Info.plist').write_bytes(plistlib.dumps(data))
shutil.copyfile(src/'resources'/'linkdesk.icns',res/'linkdesk.icns')
shutil.copyfile(src/'NOTICE.txt',res/'NOTICE.txt')
ap.macho.create_universal([build/'linkdesk-amd64',build/'linkdesk-arm64'],exe)
ap.sign(app,binary_identifier=identifier,timestamp_url='none')
assert ap.path_type(app)=='bundle'
assert ap.code_directory_identifier(ap.read_signature(exe))==identifier
issues=ap.verify_macho(exe)
# The verifier attempts CMS parsing even for an ad-hoc signature. Only the
# explicitly empty (8 byte wrapper) CMS case is expected here. Check the
# actual code pages, application metadata and all resources independently.
assert all(i['description']==f"@{i['fat_index']}: CMS error: missing further values (at position 0)" for i in issues), issues
resources=(contents/'_CodeSignature'/'CodeResources').read_bytes()
digest=lambda b:hashlib.sha256(b).digest()
files=plistlib.loads(resources)['files2']
assert {p.relative_to(contents).as_posix() for p in res.rglob('*') if p.is_file()}==set(files)
for name,entry in files.items():
    assert digest((contents/name).read_bytes())==entry['hash2']
def check_slice(thin):
    offset=32
    sig=None
    for _ in range(struct.unpack_from('<I',thin,16)[0]):
        tag,length=struct.unpack_from('<II',thin,offset)
        if tag==29:
            start,size=struct.unpack_from('<II',thin,offset+8)
            sig=thin[start:start+size]
        offset+=length
    assert sig
    magic,total,count=struct.unpack_from('>3I',sig)
    assert magic==0xfade0cc0 and total<=len(sig)
    blobs={}
    for i in range(count):
        slot,p=struct.unpack_from('>II',sig,12+i*8)
        length=struct.unpack_from('>I',sig,p+4)[0]
        blobs[slot]=sig[p:p+length]
    assert blobs[65536]==struct.pack('>II',0xfade0b01,8)
    d=blobs[0]
    magic,length,version,flags,hashes,ident,special,pages,limit,width,algo,_,power=struct.unpack_from('>9I4B',d)
    assert magic==0xfade0c02 and flags&2 and width==32 and algo==2 and limit==start
    assert d[ident:].split(b'\0')[0].decode()==identifier
    assert special==3 and pages==(limit+(1<<power)-1)>>power
    artifacts=[(contents/'Info.plist').read_bytes(),blobs[2],resources]
    for i,a in enumerate(artifacts,1):
        assert digest(a)==d[hashes-i*32:hashes-i*32+32]
    for i in range(pages):
        assert digest(thin[(i<<power):min(limit,(i+1)<<power)])==d[hashes+i*32:hashes+i*32+32]
    print('Verified all',pages,'code pages and all three metadata slots, ad-hoc signature')
raw=exe.read_bytes()
assert struct.unpack_from('>II',raw)==(0xcafebabe,2)
archs=set()
for j in (8,28):
    arch,sub,off,n,align=struct.unpack_from('>5I',raw,j)
    assert off%(1<<align)==0 and off+n<=len(raw)
    assert struct.unpack_from('<II',raw,off)==(0xfeedfacf,arch)
    check_slice(raw[off:off+n])
    archs.add(arch)
    print('slice',hex(arch),n,'bytes, offset',off)
assert archs=={0x01000007,0x0100000c}
with zipfile.ZipFile(destination,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
    for p in sorted(app.rglob('*')):
        if p.is_dir():continue
        item=zipfile.ZipInfo(p.relative_to(build).as_posix(),datetime.datetime.now().timetuple()[:6])
        item.create_system=3
        item.external_attr=(0o100755 if p==exe else 0o100644)<<16
        z.writestr(item,p.read_bytes(),compress_type=zipfile.ZIP_DEFLATED,compresslevel=9)
with zipfile.ZipFile(destination) as z:
    assert z.testzip() is None
    assert z.getinfo('LinkDesk.app/Contents/MacOS/LinkDesk').external_attr>>16==0o100755
    print(z.namelist())
