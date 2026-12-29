"""Read-only XLSX branch plan. No Git commands, network or branch selection."""
import argparse, hashlib, json, posixpath, re, sys, zipfile
from pathlib import Path, PureWindowsPath
from xml.etree import ElementTree as ET

NS={'m':'http://schemas.openxmlformats.org/spreadsheetml/2006/main'}
REL='http://schemas.openxmlformats.org/officeDocument/2006/relationships'
HEADERS=['项目','仓库路径','目标分支','实际分支']

def read_plan(workbook, project, workspace):
    raw=Path(workbook).read_bytes()
    import io
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        strings=[]
        if 'xl/sharedStrings.xml' in z.namelist():
            strings=[''.join(t.text or '' for t in si.findall('.//m:t',NS)) for si in ET.fromstring(z.read('xl/sharedStrings.xml')).findall('m:si',NS)]
        relationships={x.attrib['Id']:x.attrib['Target'] for x in ET.fromstring(z.read('xl/_rels/workbook.xml.rels'))}
        matches=[]
        for sheet in ET.fromstring(z.read('xl/workbook.xml')).findall('m:sheets/m:sheet',NS):
            target=relationships[sheet.attrib['{'+REL+'}id']]
            member=posixpath.normpath(target.lstrip('/') if target.startswith('/') else 'xl/'+target)
            if not member.startswith('xl/'):raise ValueError('Unexpected worksheet path')
            rows=[]
            for row in ET.fromstring(z.read(member)).findall('m:sheetData/m:row',NS):
                cells={}
                for c in row.findall('m:c',NS):
                    ref=c.attrib.get('r','');column=re.sub('[0-9]','',ref)
                    value=c.find('m:v',NS);text=value.text if value is not None else ''
                    if c.attrib.get('t')=='s':text=strings[int(text)]
                    elif c.attrib.get('t')=='inlineStr':text=''.join(t.text or '' for t in c.findall('.//m:t',NS))
                    cells[column]=(str(text or '').strip(), c.find('m:f',NS) is not None)
                rows.append((int(row.attrib['r']),cells))
            if not rows:continue
            headers={v[0]:k for k,v in rows[0][1].items()}
            if all(k in headers for k in HEADERS):matches.append((sheet.attrib['name'],headers,rows[1:]))
        if len(matches)!=1:raise ValueError('Expected exactly one sheet with headers: '+','.join(HEADERS))
        sheet,headers,rows=matches[0];result=[];seen={};workspace=Path(workspace).resolve()
        for rowno,cells in rows:
            values={k:cells.get(headers[k],('',False)) for k in HEADERS}
            if values['项目'][0]!=project:continue
            if any(v[1] for v in values.values()):raise ValueError(f'Formula in required cells at row {rowno}; resolve manually')
            entry={k:v[0] for k,v in values.items()};relative=PureWindowsPath(entry['仓库路径'])
            if relative.is_absolute() or relative.drive or '..' in relative.parts:raise ValueError(f'Unsafe repo path at row {rowno}')
            if not relative.parts or relative.parts[0]!=project:raise ValueError(f'Project/path mismatch at row {rowno}')
            local=workspace.joinpath(*relative.parts).resolve()
            if not local.is_relative_to(workspace):raise ValueError(f'Path escapes workspace at row {rowno}')
            key=str(relative).casefold()
            if key in seen:raise ValueError(f'Duplicate repo rows {seen[key]} and {rowno}; confirm mapping manually')
            seen[key]=rowno
            result.append({'row':rowno,'repo':entry['仓库路径'],'local_path':str(local),'target_branch':entry['目标分支'],'listed_actual_branch':entry['实际分支'],'branch_difference':entry['目标分支']!=entry['实际分支'],'branch_missing':not bool(entry['目标分支'] and entry['实际分支']),'approved_branch':None,'approval_status':'pending','git_exists':(local/'.git').exists()})
        if not result:raise ValueError('No rows for project: '+project)
        return {'workbook':str(Path(workbook).resolve()),'workbook_sha256':hashlib.sha256(raw).hexdigest(),'sheet':sheet,'project':project,'status':'awaiting_user_confirmation','network_accessed':False,'repositories':result}

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--workbook',default=r'D:\codex_code\_项目分支清单.xlsx')
    p.add_argument('--workspace',default=r'D:\codex_code')
    p.add_argument('--project',required=True)
    a=p.parse_args()
    try:print(json.dumps(read_plan(a.workbook,a.project,a.workspace),ensure_ascii=False,indent=2))
    except (ValueError,KeyError,OSError,zipfile.BadZipFile,ET.ParseError) as e:
        print('Branch plan blocked: '+str(e),file=sys.stderr);return 2
    return 0
if __name__=='__main__':sys.exit(main())
