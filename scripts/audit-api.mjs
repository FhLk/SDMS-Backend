// End-to-end HTTP audit. Credentials, session cookies, and response data are
// deliberately excluded from reports. Run with disposable, prebuilt fixtures.
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';

const [baseURL, manifestPath, credentialsPath, reportPath] = process.argv.slice(2);
if (!baseURL || !manifestPath || !credentialsPath || !reportPath) {
  throw new Error('Usage: node scripts/audit-api.mjs BASE_URL MANIFEST CREDENTIALS REPORT_JSON');
}
const fixture = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
const credentials = JSON.parse(fs.readFileSync(credentialsPath, 'utf8'));
const isolated = fixture.isolated === true;
const run = fixture.run;
const operations = [];
let route;
for (const line of fs.readFileSync('internal/server/openapi.yaml', 'utf8').split('\n')) {
  const p = /^  (\/api\/[^:]+):/.exec(line);
  if (p) route = p[1];
  const m = /^    (get|post|put|patch|delete):/.exec(line);
  if (m && route) operations.push({ method:m[1].toUpperCase(), path:route,
    re: new RegExp('^' + route.replaceAll('.', '\\.').replace(/\{[^}]+\}/g, '[^/]+') + '$') });
}
if (operations.length !== 57) throw new Error(`Unexpected route inventory: ${operations.length}`);
const results = [];
const state = { run, createdYears: [], createdUsers: [], createdTopics: [], uploadedFiles: [] };
const statePath = reportPath.replace(/\.json$/, '.state.json');
const saveState = () => fs.writeFileSync(statePath, JSON.stringify(state, null, 2));
fs.mkdirSync(path.dirname(reportPath), { recursive:true });
function operation(method, target) {
  const pathname = new URL(target, baseURL).pathname;
  const found = operations.find(o => o.method === method && o.re.test(pathname));
  return found ? `${method} ${found.path}` : `${method} ${pathname}`;
}
function note(role, method, target, scenario, expected, status, message='', durationMs=0) {
  const ok = expected.includes(status);
  const item = { role, operation:operation(method,target), scenario, expected, status, ok, durationMs:Math.round(durationMs), message };
  results.push(item);
  fs.writeFileSync(reportPath, JSON.stringify({ baseURL, run, isolated, inventory:operations.map(o=>`${o.method} ${o.path}`), results },null,2));
  console.log(`${ok?'PASS':'FAIL'} ${role} ${method} ${target} -> ${status} (${scenario})${ok?'':` ${message}`}`);
  return item;
}
class Client {
  constructor(account) { this.account = account; this.role = account?.role || 'anonymous'; this.cookies = new Map(); }
  async request(method, target, {body, expected=[200], scenario='normal', headers={}, check}={}) {
    const started = performance.now();
    const outgoing = { ...headers };
    if (this.cookies.size) outgoing.Cookie = [...this.cookies].map(([k,v])=>`${k}=${v}`).join('; ');
    let payload = body;
    if (body !== undefined && !(body instanceof FormData) && !Buffer.isBuffer(body)) {
      payload = JSON.stringify(body); outgoing['Content-Type'] = 'application/json';
    }
    try {
      const response = await fetch(new URL(target,baseURL), {method, headers:outgoing, body:payload, redirect:'error', signal:AbortSignal.timeout(30000)});
      for (const cookie of response.headers.getSetCookie()) {
        const pair = cookie.split(';',1)[0];
        const eq = pair.indexOf('=');
        if (eq >= 0) { if (/max-age=-1/i.test(cookie) || pair.slice(eq+1)==='') this.cookies.delete(pair.slice(0,eq)); else this.cookies.set(pair.slice(0,eq),pair.slice(eq+1)); }
      }
      const bytes = Buffer.from(await response.arrayBuffer());
      let json;
      if (response.headers.get('content-type')?.includes('application/json')) {
        try { json=JSON.parse(bytes.toString('utf8')); } catch {}
      }
      const recorded = note(this.role,method,target,scenario,expected,response.status,json?.message || '',performance.now()-started);
      if (recorded.ok && json && (json.status!==response.status || typeof json.message!=='string')) { recorded.ok=false; recorded.message='Invalid JSON envelope'; }
      if (recorded.ok && response.status===200 && check) {
        try { check({json,bytes,headers:response.headers}); } catch (error) { recorded.ok=false; recorded.message=error.message; }
      }
      return {status:response.status,json,data:json?.data,bytes,headers:response.headers};
    } catch (error) {
      note(this.role,method,target,scenario,expected,0,error.name + ': ' + error.message,performance.now()-started);
      return {status:0};
    }
  }
  async login(password=this.account.password) {
    return this.request('POST','/api/auth/login',{body:{username:this.account.username,password},scenario:'login'});
  }
}
function assert(condition, message) { if (!condition) throw new Error(message); }
const unknown = '00000000-0000-4000-8000-000000000001';
const clients = new Map(credentials.map(c=>[c.role,new Client(c)]));
const aca = fixture.audit_division || fixture.divisions.find(d=>d.Code==='aca');
const gen = fixture.divisions.find(d=>d.Code==='gen');
const assignees = Object.entries(fixture.profiles).filter(([r])=>r!=='admin').map(([,u])=>u.id);
const topicID = kind => fixture.topics[kind].id;
const prefix = `API AUDIT ${run} `;
const fileFieldID = fixture.topics.public.Fields.find(f=>f.Type==='file').id;
const roleUploads = new Map();
const auditPassword = 'Audit!' + crypto.randomBytes(16).toString('hex');
function form(fields, content='audit evidence') {
  const f=new FormData();
  for (const [key,value] of Object.entries(fields)) f.set(key,value);
  f.set('file',new Blob([content],{type:'text/plain'}),'audit-evidence.txt');
  return f;
}
function values(kind, role, uploaded) {
  const answer = {};
  for (const f of fixture.topics[kind].Fields) {
    if (f.Type==='file') { if(uploaded) answer[f.id]=[uploaded]; continue; }
    answer[f.id]=({text:`${run} answer ${role}`,para:'API audit paragraph',num:12.5,date:'2026-12-10',choice:'A',multichoice:['A','C'],link:`https://drive.google.com/file/d/${run}-${role}/view?usp=sharing`})[f.Type];
  }
  return answer;
}
function topicBody(role, division=aca.id) {
  return { division_id:division,title:`${prefix}${role} created`,due_date:'2099-12-31',is_secret:false,
    assignee_ids:assignees,fields:[{position:1,type:'link',label:'Evidence link',required:true}] };
}

try {
  const anonymous = new Client();
  await anonymous.request('GET','/api/health',{scenario:'public health'});
  await anonymous.request('POST','/api/auth/login',{body:{},expected:[400],scenario:'missing login credentials'});
  await anonymous.request('POST','/api/auth/logout',{scenario:'anonymous logout is idempotent'});
  // Verify the authentication boundary for every operation, using no real IDs.
  for (const op of operations) {
    if (['POST /api/auth/login','POST /api/auth/logout','GET /api/health'].includes(`${op.method} ${op.path}`)) continue;
    if (!isolated && !fixture.audit_division && (op.path==='/api/admin/divisions/{code}/head' || op.path==='/api/admin/years/{year}/current')) continue;
    const target=op.path.replace(/\{(?:topic|file|user|notification)_id\}/g,unknown).replaceAll('{code}',aca.Code).replaceAll('{year}',isolated?'2999':'invalid-audit');
    await anonymous.request(op.method,target,{body:['POST','PUT','PATCH'].includes(op.method)?{}:undefined,expected:[401],scenario:'authentication required'});
  }
  for (const c of clients.values()) await c.login();
  // Complete each role independently, so a failure in one write does not hide
  // downstream routes behind missing fixtures.
  for (const role of ['teacher','executive','division_head','admin'].filter(r=>clients.has(r))) {
    const c=clients.get(role);
    const manager=role==='admin'||role==='division_head';
    const reporter=role==='executive'||role==='division_head';
    const assigned=role!=='admin';
    const myProfile=fixture.profiles[role];
    const profile=await c.request('GET','/api/me',{check:({json})=>assert(json.data.role===role,'Incorrect role returned')});
    await c.request('GET',`/api/users/${unknown}/avatar`,{expected:[404],scenario:'unknown avatar'});
    for (const target of ['/api/health','/api/users','/api/years','/api/divisions','/api/home','/api/me/pending','/api/me/submissions','/api/search?q='+run,`/api/divisions/${aca.Code}/topics`]) await c.request('GET',target);
    await c.request('GET','/api/me/files.zip',{check:({bytes})=>assert(bytes.subarray(0,2).toString()==='PK','Invalid ZIP archive')});
    await c.request('PATCH','/api/me',{body:{first_name:myProfile.FirstName},scenario:'valid profile update'});
    await c.request('PATCH','/api/me',{body:{is_admin:true},expected:[400],scenario:'reject self role escalation'});
    // Leave any existing fixture photo untouched.
    if (profile.data?.avatar_url === null) {
      const photo = new FormData();
      const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64');
      photo.append('file', new Blob([pixel], {type:'image/png'}), 'avatar.png');
      const saved = await c.request('PUT','/api/me/avatar',{body:photo,check:({json})=>assert(json.data.avatar_url?.startsWith('/api/me/avatar?'), 'Missing avatar URL')});
      if (saved.status === 200) {
        await c.request('GET','/api/me/avatar',{check:({headers})=>assert(headers.get('content-type')==='image/png','Expected PNG avatar')});
        await c.request('GET',`/api/users/${saved.data.user_id}/avatar`,{check:({headers})=>assert(headers.get('content-type')==='image/png','Expected directory avatar')});
        await c.request('DELETE','/api/me/avatar',{check:({json})=>assert(json.data.avatar_url===null,'Avatar not cleared')});
        await c.request('GET','/api/me/avatar',{expected:[404],scenario:'removed avatar'});
      }
    }
    for (const suffix of ['stats','dashboard','audit-logs','reports','reports/export?format=xlsx','reports/export?format=pdf']) {
      await c.request('GET',`/api/divisions/${aca.Code}/`+suffix,{expected:[reporter?200:403],scenario:'division role scope',check:({bytes})=>{
        if(suffix.endsWith('format=pdf'))assert(bytes.subarray(0,4).toString()==='%PDF','Invalid PDF export');
        if(suffix.endsWith('format=xlsx'))assert(bytes.subarray(0,2).toString()==='PK','Invalid Excel export');
      }});
    }
    if(role==='division_head') await c.request('GET','/api/divisions/gen/dashboard',{expected:[403],scenario:'head denied another division'});
    for (const target of ['/api/executive/reports','/api/executive/reports/export?format=xlsx','/api/executive/reports/export?format=pdf']) {
      await c.request('GET',target,{expected:[role==='executive'?200:403],scenario:'executive-only report',check:({bytes})=>{
        if(target.endsWith('format=pdf'))assert(bytes.subarray(0,4).toString()==='%PDF','Invalid PDF export');
        if(target.endsWith('format=xlsx'))assert(bytes.subarray(0,2).toString()==='PK','Invalid Excel export');
      }});
    }
    const notifications=await c.request('GET','/api/me/notifications');
    const notice=notifications.data?.items?.[0];
    await c.request('POST',`/api/me/notifications/${notice?.notification_id||unknown}/read`,{expected:[notice?200:404],scenario:notice?'read own notification':'unknown notification'});
    if(notice) for(const other of clients.values()) if(other!==c) await other.request('POST',`/api/me/notifications/${notice.notification_id}/read`,{expected:[404],scenario:'notification ownership'});
    for(const kind of ['public','secret']) await c.request('GET',`/api/topics/${topicID(kind)}`);
    await c.request('GET',`/api/topics/${topicID('public')}/pending-names`,{expected:[(manager||role==='executive')?200:403]});
    await c.request('GET',`/api/topics/${topicID('public')}/my-submission`,{expected:[assigned?200:403]});
    const draftPath=`/api/topics/${topicID('public')}/my-draft`;
    await c.request('GET',draftPath,{expected:[assigned?200:403]});
    const savedDraft=await c.request('PUT',draftPath,{body:{values:values('public',role),revision:0},expected:[assigned?200:403],scenario:'valid draft'});
    if(savedDraft.status===200) {
      await c.request('PUT',draftPath,{body:{values:values('public',role),revision:0},expected:[409],scenario:'stale draft revision'});
    }
    await c.request('DELETE',draftPath,{expected:[assigned?200:403]});
    const created=await c.request('POST','/api/topics',{body:topicBody(role),expected:[manager?200:403],scenario:'create own-division topic'});
    const createdTopic=created.data?.topic_id;
    if(createdTopic) { state.createdTopics.push(createdTopic);saveState(); }
    if(role==='division_head') await c.request('POST','/api/topics',{body:topicBody(role,gen.id),expected:[403],scenario:'head denied topic in another division'});
    const managedTarget=createdTopic||topicID('empty');
    await c.request('PATCH',`/api/topics/${managedTarget}`,{body:{title:prefix+role+' edited'},expected:[manager?200:403]});
    await c.request('POST',`/api/topics/${managedTarget}/close`,{expected:[manager?200:403]});
    await c.request('POST',`/api/topics/${managedTarget}/reopen`,{expected:[manager?200:403]});
    await c.request('DELETE',`/api/topics/${managedTarget}`,{expected:[manager?200:403]});
    // Real upload, draft, submission, inline/download and cross-role file checks.
    for (const kind of ['public','secret']) {
      const work=fixture.topics[kind];
      const uploadField=work.Fields.find(f=>f.Type==='file').id;
      const content=`${run} ${role} ${kind} evidence`;
      const uploaded=await c.request('POST','/api/uploads',{body:form({topic_id:work.id,field_id:uploadField},content),expected:[assigned?200:403],scenario:kind+' file upload'});
      const uploadedID=uploaded.data?.file_id;
      if(uploadedID) {state.uploadedFiles.push(uploadedID);saveState();roleUploads.set(role+':'+kind,{id:uploadedID,content});}
      if(assigned) await c.request('PUT',`/api/topics/${work.id}/my-submission`,{body:{values:{[work.Fields.find(f=>f.Type==='link').id]:'javascript:alert(1)'}},expected:[400],scenario:'invalid/required submission values'});
      await c.request('PUT',`/api/topics/${work.id}/my-submission`,{body:{values:values(kind,role,uploadedID)},expected:[assigned?200:403],scenario:kind+' submission'});
      await c.request('GET',`/api/topics/${work.id}/my-submission`,{expected:[assigned?200:403],scenario:'read submitted values'});
      if(uploadedID) {
        await c.request('GET',`/api/files/${uploadedID}`,{check:({bytes})=>assert(bytes.toString()===content,'Downloaded bytes differ')});
        await c.request('GET',`/api/files/${uploadedID}?download=true`,{check:({headers})=>assert(headers.get('content-disposition')?.includes('attachment'),'Missing attachment disposition')});
        await c.request('DELETE',`/api/uploads/${uploadedID}`,{expected:[409],scenario:'attached file cannot be deleted directly'});
      }
    }
    const staged=await c.request('POST','/api/uploads',{body:form({topic_id:topicID('public'),field_id:fileFieldID}),expected:[assigned?200:403],scenario:'staged file for deletion'});
    const stagedID=staged.data?.file_id;
    if(stagedID) { state.uploadedFiles.push(stagedID);saveState(); }
    await c.request('DELETE',`/api/uploads/${stagedID||unknown}`,{expected:[stagedID?200:404],scenario:stagedID?'delete own staged upload':'unknown upload'});
    await c.request('GET',`/api/files/${unknown}`,{expected:[404],scenario:'unknown file'});
    for (const target of ['/api/admin/overview','/api/admin/audit-logs','/api/admin/users','/api/admin/divisions','/api/admin/years','/api/admin/users/import/template.csv','/api/admin/users/import/template.xlsx']) {
      await c.request('GET',target,{expected:[role==='admin'?200:403],scenario:'administrator-only endpoint'});
    }
    const tempUsername=`audit.${run}.${role.replace('division_','')}`;
    const newUser=await c.request('POST','/api/admin/users',{body:{username:tempUsername,password:auditPassword,first_name:'API audit',last_name:run},expected:[role==='admin'?200:403],scenario:'create test user'});
    const userID=newUser.data?.user_id||unknown;
    if(newUser.data?.user_id){state.createdUsers.push(newUser.data.user_id);saveState();}
    await c.request('PATCH',`/api/admin/users/${userID}`,{body:{first_name:'Updated API audit'},expected:[role==='admin'?(userID===unknown?404:200):403],scenario:'update fixture user'});
    await c.request('POST',`/api/admin/users/${userID}/password`,{body:{password:auditPassword+'Changed'},expected:[role==='admin'?(userID===unknown?404:200):403],scenario:'reset fixture password'});
    const csv=`คำนำหน้า,ชื่อ,นามสกุล,username,รหัสผ่านเริ่มต้น\nนาย,API Audit,${run},audit.${run}.${role.replace('division_','')}.csv,${auditPassword}\n`;
    const importForm=new FormData();importForm.set('file',new Blob(['\ufeff'+csv],{type:'text/csv'}),'audit-users.csv');
    await c.request('POST','/api/admin/users/import',{body:importForm,expected:[role==='admin'?200:403],scenario:'import test CSV'});
    const spreadsheetPath=path.join(path.dirname(manifestPath),'audit-import.xlsx');
    if(fs.existsSync(spreadsheetPath)){
      const spreadsheetForm=new FormData();spreadsheetForm.set('file',new Blob([fs.readFileSync(spreadsheetPath)],{type:'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'}),'audit-users.xlsx');
      await c.request('POST','/api/admin/users/import',{body:spreadsheetForm,expected:[role==='admin'?200:403],scenario:'import test XLSX'});
    }
    const currentYear=fixture.current_year.Year;
    await c.request('POST','/api/admin/years',{body:{year:currentYear},expected:[role==='admin'?409:403],scenario:'duplicate academic year rejected'});
    const yearList=role==='admin'?await c.request('GET','/api/admin/years',{scenario:'academic years before fixture creation'}):null;
    const testYear=Array.from({length:99},(_,i)=>2900+i).find(y=>!yearList?.data?.some(item=>item.year===y));
    const newYear=await c.request('POST','/api/admin/years',{body:{year:testYear,current_semester:1},expected:[role==='admin'?200:403],scenario:'create unused fixture academic year'});
    if(newYear.data?.academic_year_id){state.createdYears.push({academic_year_id:newYear.data.academic_year_id,year:testYear});saveState();}
    if(isolated || fixture.audit_division) {
      await c.request('PUT',`/api/admin/divisions/${aca.Code}/head`,{body:{user_id:fixture.profiles.division_head.id},expected:[role==='admin'?200:403],scenario:'set same disposable head'});
      await c.request('POST',`/api/admin/years/${isolated?currentYear:'invalid-audit'}/current`,{body:{current_semester:fixture.current_year.CurrentSemester},expected:[role==='admin'?(isolated?200:400):403],scenario:isolated?'set disposable current period':'invalid year rejected without changing production period'});
      if(role==='admin'&&newYear.data?.academic_year_id){
        await c.request('POST',`/api/admin/years/${testYear}/current`,{body:{current_semester:2},scenario:'switch disposable academic year and semester'});
        await c.request('POST',`/api/admin/years/${currentYear}/current`,{body:{current_semester:fixture.current_year.CurrentSemester},scenario:'restore disposable current period'});
      }
    } else {
      for(const [method,target] of [['PUT','/api/admin/divisions/aca/head'],['POST',`/api/admin/years/${currentYear}/current`]]) {
        results.push({role,operation:operation(method,target),scenario:'protected production global setting',status:null,ok:null,blocked:true,message:'Executed against disposable database only; no production head or period mutation'});
      }
    }
    await c.request('POST','/api/me/password',{body:{current_password:'incorrect-audit-password',new_password:auditPassword},expected:[400],scenario:'incorrect current password rejected'});
    const changed=await c.request('POST','/api/me/password',{body:{current_password:c.account.password,new_password:auditPassword},scenario:'change own test password'});
    if(changed.status===200) {
      await c.request('GET','/api/me',{expected:[401],scenario:'password change revokes old session'});
      await c.login(auditPassword);
      const restored=await c.request('POST','/api/me/password',{body:{current_password:auditPassword,new_password:c.account.password},scenario:'restore original test password'});
      if(restored.status!==200) throw new Error('Original test password could not be restored; stop audit and repair the named test account');
    }
    await c.login();
    await c.request('POST','/api/auth/logout');
    await c.request('GET','/api/me',{expected:[401],scenario:'logout revokes session'});
    await c.login();
  }
  // Check actual stored file ownership with all tested roles after submission.
  for(const [owner,uploaded] of roleUploads) {
    const [ownerRole,kind]=owner.split(':');
    for(const [role,c] of clients) {
      const secretAllowed=role===ownerRole||role==='executive'||role==='division_head'||(role==='admin' && fixture.topics.secret.CreatedByID===fixture.profiles.admin.id);
      await c.request('GET','/api/files/'+uploaded.id,{expected:[kind==='public'||secretAllowed?200:403],scenario:`${kind} file owned by ${ownerRole}`});
    }
  }
  // Data exposure checks inspect bodies locally and store only the assertion.
  for(const [role,c] of clients) {
    await c.request('GET',`/api/topics/${topicID('secret')}`,{scenario:'secret answers are scoped',check:({json})=>{
      if(role==='teacher') assert(!JSON.stringify(json).includes(run+' answer executive'),'Another user secret answer exposed');
    }});
    await c.request('POST','/api/auth/logout');
  }
} finally {
  saveState();
  const summary = {};
  for(const role of ['anonymous',...clients.keys()]) {
    const rows=results.filter(r=>r.role===role);
    summary[role]={requests:rows.filter(r=>r.status!==null).length,passed:rows.filter(r=>r.ok===true).length,failed:rows.filter(r=>r.ok===false).length,blocked:rows.filter(r=>r.blocked).length,
      coveredOperations:new Set(rows.filter(r=>r.status!==null).map(r=>r.operation)).size,
      missingOperations:operations.map(o=>`${o.method} ${o.path}`).filter(op=>!rows.some(r=>r.operation===op&&r.status!==null))};
  }
  fs.writeFileSync(reportPath,JSON.stringify({baseURL,run,isolated,inventory:operations.map(o=>`${o.method} ${o.path}`),summary,results},null,2));
  console.log(JSON.stringify({summary,reportPath}));
  if(results.some(r=>r.ok===false)) process.exitCode=1;
}
