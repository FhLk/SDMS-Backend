// Completes production coverage on an explicitly marked temporary division.
// No request that changes a real division or the current period is permitted.
import fs from 'node:fs';
import crypto from 'node:crypto';
const [base,manifestPath,credentialsPath,reportPath,baselinePath]=process.argv.slice(2);
const f=JSON.parse(fs.readFileSync(manifestPath,'utf8'));
const baseline=JSON.parse(fs.readFileSync(baselinePath,'utf8'));
const accounts=JSON.parse(fs.readFileSync(credentialsPath,'utf8'));
const division=f.audit_division;
if(!division || division.Code!=='a'+f.run.slice(0,7) || division.Name!==`API AUDIT ${f.run} division` || ['aca','bud','per','gen'].includes(division.Code)) throw new Error('Only the named temporary audit division is allowed');
const results=[];
class Client{
  constructor(account){this.account=account;this.role=account?.role||'anonymous';this.cookie='';}
  async call(method,p,body,expected=200,scenario='normal'){
    const headers={};if(this.cookie)headers.Cookie=this.cookie;
    if(body!==undefined)headers['Content-Type']='application/json';
    const response=await fetch(new URL(p,base),{method,headers,body:body===undefined?undefined:JSON.stringify(body),redirect:'error',signal:AbortSignal.timeout(25000)});
    for(const cookie of response.headers.getSetCookie())this.cookie=cookie.split(';')[0];
    const json=await response.json();
    const operation=p.includes('/head')?`${method} /api/admin/divisions/{code}/head`:p.endsWith('/current')?`${method} /api/admin/years/{year}/current`:`${method} ${p}`;
    results.push({role:this.role,operation,scenario,expected:[expected],status:response.status,ok:response.status===expected,message:json.message});
    console.log(`${response.status===expected?'PASS':'FAIL'} ${this.role} ${method} ${p} -> ${response.status} (${scenario})`);
    fs.writeFileSync(reportPath,JSON.stringify({baseURL:base,run:f.run,results},null,2));
    if(response.status!==expected)throw new Error(`Unexpected status ${response.status} for ${operation}`);
    return json.data;
  }
  async login(){await this.call('POST','/api/auth/login',{username:this.account.username,password:this.account.password});}
}
const clients=accounts.map(a=>new Client(a));
const admin=clients.find(c=>c.role==='admin');
const head=clients.find(c=>c.role==='division_head');
const realHeads=new Map(baseline.divisions.filter(d=>['aca','bud','per','gen'].includes(d.Code)).map(d=>[d.Code,d.HeadUserID]));
async function verifyRealHeads(){
  const rows=await admin.call('GET','/api/admin/divisions');
  for(const [code,id]of realHeads)if(rows.find(d=>d.code===code)?.head_user?.user_id!==id)throw new Error('A real division head differs from baseline; stop audit');
}
let replaced=false;
let realHeadsPreserved=false;
try{
  for(const c of clients)await c.login();
  await verifyRealHeads();
  const anonymous=new Client();
  await anonymous.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:f.profiles.division_head.id},401,'temporary division authentication boundary');
  await anonymous.call('POST','/api/admin/years/invalid-audit/current',{},401,'current period authentication boundary');
  for(const c of clients){
    await c.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:f.profiles.division_head.id},c.role==='admin'?200:403,'temporary division role matrix');
    await c.call('POST','/api/admin/years/invalid-audit/current',{},c.role==='admin'?400:403,'invalid year rejected without changing current period');
  }
  const candidate=await admin.call('POST','/api/admin/users',{username:`audit.${f.run}.replacement`,password:'Audit!'+crypto.randomBytes(18).toString('hex'),first_name:'API Audit Replacement',last_name:f.run});
  await admin.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:f.profiles.executive.id},409,'executive cannot be appointed');
  await admin.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:candidate.user_id},200,'replace temporary head');
  replaced=true;
  const revoked=await head.call('GET','/api/me');
  if(revoked.role!=='teacher')throw new Error('Old temporary head retained its role');
  await admin.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:f.profiles.division_head.id},200,'restore temporary head');
  replaced=false;
  const restored=await head.call('GET','/api/me');
  if(restored.role!=='division_head')throw new Error('Restored temporary head has incorrect role');
  await verifyRealHeads();
  realHeadsPreserved=true;
}finally{
  if(replaced)await admin.call('PUT',`/api/admin/divisions/${division.Code}/head`,{user_id:f.profiles.division_head.id},200,'restore temporary head after failure');
  for(const c of clients)if(c.cookie)await c.call('POST','/api/auth/logout');
  fs.writeFileSync(reportPath,JSON.stringify({baseURL:base,run:f.run,realHeadsPreserved,results},null,2));
}
