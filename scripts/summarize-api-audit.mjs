import fs from 'node:fs';
import path from 'node:path';
const [directory,markdownPath,jsonPath]=process.argv.slice(2);
if(!directory||!markdownPath||!jsonPath)throw new Error('Usage: node scripts/summarize-api-audit.mjs AUDIT_DIRECTORY REPORT_MD REPORT_JSON');
const read=name=>JSON.parse(fs.readFileSync(path.join(directory,name),'utf8'));
const before=read('production-before.json');
const afterSources=['production-after.json','production-head-after.json','production-head-matrix.json'].map(read);
const local=read('local-after.json');
const cleanup=read('cleanup-verification.json');
if(!cleanup.original_heads_preserved||!cleanup.original_current_period_preserved||!cleanup.fixture_years_removed||!cleanup.original_passwords_verified)throw new Error('Cleanup verification is incomplete');
const production=afterSources.flatMap(s=>s.results).filter(r=>r.status!==null);
const roles=['admin','executive','teacher','division_head'];
const labels={admin:'แอดมิน',executive:'ผู้บริหาร',teacher:'ครู',division_head:'หัวหน้าฝ่ายทดสอบ',anonymous:'ไม่ได้ล็อกอิน'};
const statistics=(rows,role)=>{
  const selected=rows.filter(r=>r.role===role);
  return {requests:selected.length,passed:selected.filter(r=>r.ok===true).length,failed:selected.filter(r=>r.ok===false).length,
    operations:before.inventory.filter(op=>selected.some(r=>r.operation===op)).length,
    missing:before.inventory.filter(op=>!selected.some(r=>r.operation===op))};
};
const oldFailures=before.results.filter(r=>r.ok===false);
const failureOperations=[...new Set(oldFailures.map(r=>r.operation))].sort();
const productionSummary=Object.fromEntries([...roles,'anonymous'].map(role=>[role,statistics(production,role)]));
const localSummary=Object.fromEntries([...roles,'anonymous'].map(role=>[role,statistics(local.results,role)]));
for(const [name,summary]of Object.entries({production:productionSummary,local:localSummary}))for(const [role,s]of Object.entries(summary)){
  if(s.failed||s.operations!==before.inventory.length)throw new Error(`Incomplete ${name} ${role}: ${JSON.stringify(s)}`);
}
const artifact={date:'2026-12-10',run:before.run,productionURL:before.baseURL,
  cause:'sdms_app lacked SELECT/INSERT/UPDATE/DELETE privileges on audit_logs, submission_drafts, draft_files and notifications',
  repair:'go run ./cmd/migrate -permissions-only -runtime-role sdms_app',
  cleanup,
  before:{failedCases:oldFailures.length,failedOperations:failureOperations,results:before.results},
  after:{productionSummary,localSummary,productionResults:production,localResults:local.results},
  constraints:['Production heads were changed only on a temporary API AUDIT division, never aca/bud/per/gen.',
    'Production current academic year was tested with an invalid year (400/403/401), without changing the current period. Valid year/semester switching was tested in the disposable database.',
    'Expected 400/401/403/404/409 responses are successful rejection tests, not service failures.',
    'Original test account passwords were restored; temporary fixtures were removed; audit events are retained.']};
fs.mkdirSync(path.dirname(markdownPath),{recursive:true});
fs.writeFileSync(jsonPath,JSON.stringify(artifact,null,2));
const lines=[
  '# ผลตรวจ API ทุกเส้นและทุกบทบาท — 10 ธันวาคม 2026','',
  `ตรวจบน production ${before.baseURL} ด้วยบัญชี test.admin, test.executive, test.teacher และบัญชีหัวหน้าฝ่ายชั่วคราวที่สร้างเฉพาะรอบ ${before.run} รวม ${before.inventory.length} operations ตาม OpenAPI ทั้งสี่บทบาท และกรณีไม่ล็อกอิน`,'',
  '## สาเหตุและการแก้ไข','',
  `ก่อนแก้พบข้อผิดพลาด ${oldFailures.length} กรณี ครอบคลุม ${failureOperations.length} operations ปัญหาร่วมคือ runtime database role \`sdms_app\` ไม่มีสิทธิ์บน \`audit_logs\`, \`submission_drafts\`, \`draft_files\`, \`notifications\` ขณะที่อ่าน/เขียนตารางเดิมและสร้าง session ได้ จึง login ได้ แต่หลาย workflow ตอบ 500`,'',
  'แก้สิทธิ์บน Supabase แล้วด้วยคำสั่งด้านล่าง โดยให้ CRUD เฉพาะ 12 ตารางของแอป และให้ SELECT/INSERT บน audit_logs ไม่มีสิทธิ์ UPDATE/DELETE ของ audit log และไม่ให้สิทธิ์กับ PUBLIC, anon, authenticated หรือตาราง legacy ที่ไม่ใช้ ไม่ต้อง deploy หรือ restart เพื่อให้ GRANT มีผล','',
  '```powershell','go run ./cmd/migrate -permissions-only -runtime-role sdms_app','```','',
  '## ผลหลังแก้','',
  '| บทบาท | Production: ผ่าน/ทั้งหมด | Operations ที่ตรวจ | ฐานข้อมูลแยก: ผ่าน/ทั้งหมด | Operations ที่ตรวจ |',
  '| --- | ---: | ---: | ---: | ---: |',
];
for(const role of [...roles,'anonymous']){
  const p=productionSummary[role],l=localSummary[role];
  lines.push(`| ${labels[role]} | ${p.passed}/${p.requests} | ${p.operations}/${before.inventory.length} | ${l.passed}/${l.requests} | ${l.operations}/${before.inventory.length} |`);
}
lines.push('',`Production ผ่าน ${production.length} กรณี และฐานข้อมูลแยกผ่าน ${local.results.length} กรณี ไม่มีกรณีล้มเหลวหลังแก้ การตอบ 400/401/403/404/409 นับว่าผ่านเมื่อเป็นผลที่คาดไว้ตาม validation, สิทธิ์ หรือสถานะของข้อมูล`,'',
  'ฐานข้อมูลแยกใช้ runtime role ที่ไม่ใช่ superuser และไม่ได้เป็นเจ้าของตาราง เพื่อยืนยันว่า workflow ทำงานได้ด้วยสิทธิ์ที่กำหนดจริง ไม่ได้ผ่านเพราะใช้ postgres เจ้าของตาราง','',
  'ทดสอบการอัปโหลด/อ่าน/ดาวน์โหลด/ลบไฟล์ staged, การกันลบไฟล์ attached, การส่งและอ่านคำตอบทั้งเจ็ดชนิด, ร่างและ revision conflict, แจ้งเตือนและ ownership, การนำเข้า CSV/XLSX, ZIP, Excel/PDF, โปรไฟล์, เปลี่ยนรหัสผ่าน/เพิกถอน session/คืนรหัสเดิม, การตั้งหัวหน้า และขอบเขตการดูข้อมูลของแต่ละบทบาท','',
  '## จุดที่ล้มเหลวก่อนแก้','',
  '| Operation | บทบาทที่พบปัญหา | หลังแก้ |','| --- | --- | --- |');
for(const op of failureOperations){
  const affected=[...new Set(oldFailures.filter(r=>r.operation===op).map(r=>labels[r.role]))].join(', ');
  lines.push(`| \`${op}\` | ${affected} | ผ่าน |`);
}
lines.push('', `## Matrix ครบ ${before.inventory.length} operations บน production`,'',
  'ช่องแสดง HTTP statuses จากทุกกรณีของ operation นั้น รวมกรณีที่จงใจทดสอบ rejection เช่น 401 หลัง logout/เปลี่ยนรหัสผ่าน และ 404 ของ UUID ที่ไม่มีอยู่ ดู scenario รายกรณีในไฟล์ JSON','',
  '| Operation | แอดมิน | ผู้บริหาร | ครู | หัวหน้าฝ่ายทดสอบ |','| --- | --- | --- | --- | --- |');
for(const op of before.inventory){
  const cells=roles.map(role=>[...new Set(production.filter(r=>r.role===role&&r.operation===op).map(r=>r.status))].sort((a,b)=>a-b).join('/'));
  lines.push(`| \`${op}\` | ${cells.join(' | ')} |`);
}
lines.push('', '## ขอบเขตและการเก็บกวาด','',
  '- การแต่งตั้งและเปลี่ยนหัวหน้าทดสอบบน production ใช้ฝ่ายชั่วคราวชื่อ API AUDIT เท่านั้น ตรวจว่าหัวหน้าของ aca/bud/per/gen ตรงกับก่อนทดสอบ และลบฝ่าย/บัญชีหัวหน้าชั่วคราวแล้ว',
  '- Production ไม่สลับปีปัจจุบันจริง เส้น current ทดสอบการปฏิเสธ year ที่ผิดและสิทธิ์ของทุกบทบาท ส่วนการสลับปี/ภาคเรียนสำเร็จและคืนค่าเดิมทดสอบครบในฐานข้อมูลแยก',
  '- ลบหัวข้อ คำตอบ ร่าง แจ้งเตือน ไฟล์ R2 และผู้ใช้/ปีที่สร้างเป็น fixtures แล้ว เก็บ audit events ไว้ตามหน้าที่ของระบบ',
  '- บัญชี test.admin, test.executive, test.teacher ยังใช้รหัสเดิมและบทบาทเดิม การทดสอบรหัสผ่านยกเลิก sessions เดิม จึงควร login ใหม่',
  '- ไม่ได้ทดสอบ load, browser CORS, third-party cookie policies หรือความพร้อมใช้งานของลิงก์ภายนอก รายงานนี้ตรวจ HTTP/API behavior และสิทธิ์ฝั่ง backend',
  '', '## ทำซ้ำ','',
  'ใช้ cmd/audit-fixtures เตรียม fixtures ที่ระบุ run ID และ scripts/audit-api.mjs ตรวจ HTTP ตาม inventory จาก OpenAPI รายงานไม่บันทึกรหัสผ่าน session cookies หรือข้อมูลคำตอบ ส่วน scripts/audit-production-head.mjs ยอมรับเฉพาะรหัส/ชื่อฝ่ายทดสอบที่ตรงกับ manifest และไม่ส่งคำสั่งเปลี่ยนหัวหน้าฝ่ายจริง','',
  '```powershell',
  'node scripts/audit-api.mjs BASE_URL FIXTURES_JSON CREDENTIALS_JSON RESULTS_JSON',
  '```','',
  `ผลรายกรณี: [${path.basename(jsonPath)}](${path.basename(jsonPath)})`,''
);
fs.writeFileSync(markdownPath,lines.join('\n'));
console.log(JSON.stringify({beforeFailedCases:oldFailures.length,beforeFailedOperations:failureOperations.length,productionCases:production.length,localCases:local.results.length,productionSummary,localSummary,markdownPath}));
