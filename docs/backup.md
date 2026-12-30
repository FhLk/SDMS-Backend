# สำรองข้อมูล SDMS ไปยัง Cloudflare R2

งาน [GitHub Actions](../.github/workflows/backup.yml) เรียก `go run ./cmd/backup create` ผ่านไบนารีที่ build จากโปรเจกต์นี้ ข้อมูลถูกเข้ารหัสในหน่วยความจำแล้วส่งตรงไปยัง Bucket สำรองแยก ไม่มีไฟล์สำรองหรือไฟล์ dump ชั่วคราวบนดิสก์ ไม่มี GitHub Artifact และไม่มีงาน Windows หากตั้งค่าปลายทางไม่ครบ คำสั่งจะหยุดพร้อมรหัสออกที่ไม่เป็นศูนย์

## เตรียมปลายทาง

1. สร้าง Bucket สำรองส่วนตัวคนละชื่อกับ Bucket ต้นทาง เช่น `sdms-backups` จำกัดสิทธิ์ token ให้เฉพาะ Bucket นี้ ห้ามเปิด public access หรือใช้ lifecycle ลบ object ตามอายุทั้ง Bucket เพราะไฟล์เก่าอาจยังอยู่ในชุดปัจจุบัน
2. ต้นทางใช้ token อ่านอย่างเดียวที่ list และ get ไฟล์ได้ ฐานข้อมูลใช้ URL [Supabase แบบ direct หรือ Session pooler](https://supabase.com/docs/guides/database/connecting-to-postgres) พอร์ต 5432 ผ่าน TLS ใช้ role ที่อ่านทุกแถวและ sequence ใน schema ได้
3. เตรียมกุญแจ age แบบ hybrid สำหรับกู้คืน เก็บกุญแจส่วนตัวไว้ในที่ปลอดภัยแยกจาก Bucket หากมีกุญแจเดิมให้ใช้คำสั่งด้านล่างเพื่อแสดงเฉพาะกุญแจสาธารณะ กำหนด `BACKUP_KEY_FILE` เป็นพาธกุญแจเดิม หรือใช้ `BACKUP_AGE_IDENTITY` ผ่านระบบจัดการข้อมูลลับบนเครื่องกู้คืน ค่าเริ่มต้นอ่านกุญแจที่มีอยู่ใน `$HOME/.sdms/backup.agekey` คำสั่งนี้ไม่สร้างไฟล์กุญแจ

```powershell
go run ./cmd/backup recipient
```

สำหรับการติดตั้งใหม่ที่ไม่มีกุญแจเดิม ใช้ [age-keygen](https://github.com/FiloSottile/age) รุ่นที่รองรับ hybrid key เก็บกุญแจส่วนตัวในระบบจัดการความลับและทดสอบกู้คืนก่อนเปิดใช้งาน หากเปลี่ยน recipient ระบบจะเริ่มชุดข้อมูลแยก ต้องเก็บกุญแจเดิมสำหรับเปิดชุดก่อนหน้า

## เปิดใช้งานบน GitHub

ตั้งค่าใน Settings → Secrets and variables → Actions ของ Backend

| ประเภท | ชื่อ | ค่า |
|---|---|---|
| Secret | `BACKUP_DATABASE_URL` | URL ของฐานต้นทาง |
| Secret | `R2_ACCOUNT_ID` | บัญชี Cloudflare ต้นทาง |
| Secret | `SOURCE_R2_ACCESS_KEY_ID`, `SOURCE_R2_SECRET_ACCESS_KEY` | สิทธิ์อ่านต้นทาง |
| Secret | `BACKUP_R2_ACCOUNT_ID` | บัญชี Cloudflare ปลายทาง |
| Secret | `BACKUP_R2_ACCESS_KEY_ID`, `BACKUP_R2_SECRET_ACCESS_KEY` | token แยกสำหรับ list, get และ put ปลายทาง หากเปิดล้างข้อมูลต้องลบได้ด้วย |
| Variable | `R2_BUCKET`, `BACKUP_R2_BUCKET` | ชื่อ Bucket ต้นทางและสำรองคนละชื่อ |
| Variable | `BACKUP_AGE_RECIPIENT` | กุญแจสาธารณะขึ้นต้นด้วย `age1pq1` เท่านั้น |
| Variable | `SDMS_BACKUP_ENABLED` | ตั้ง `true` เพื่อเปิดรอบรายวัน |
| Variable | `SDMS_BACKUP_PRUNE` | ตั้ง `true` เมื่อพร้อมลบข้อมูลเก่าตามนโยบาย ค่าเริ่มต้นแสดงจำนวนที่จะลบเท่านั้น |

**อย่าใส่กุญแจถอดรหัสใน GitHub Actions** เมื่อนำ workflow ขึ้น default branch แล้วให้รัน Actions → SDMS cloud backup → Run workflow จาก branch นั้น ทดสอบกู้คืนชุดแรกก่อนเปิดรอบรายวัน ตรวจผลและการแจ้งเตือนงานล้มเหลวใน GitHub Actions

กำหนดรอบเวลา 02.00 น. ประเทศไทยทุกวัน (`0 19 * * *` UTC) [งานตามกำหนดของ GitHub](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule) อาจเริ่มล่าช้า ตรวจวันที่ของจุดกู้คืนล่าสุดด้วย `list` เป็นระยะ ระบบจะไม่รันสองรอบพร้อมกันภายใน workflow นี้ หลีกเลี่ยงรันคำสั่งเองพร้อมกับงานที่กำลังทำอยู่

## ข้อมูลที่สำรอง

- ฐานข้อมูลใช้ [pg_dump](https://www.postgresql.org/docs/17/app-pgdump.html) แบบ custom ทุกครั้ง เฉพาะ schema `sdms` แบ่งเป็นส่วนละ 16 MiB ครอบคลุมข้อมูลในตาราง รวมถึง session และ audit ไม่รวม role, grant, schema อื่น หรือการตั้งค่า Worker
- R2 สำรองทุก object ปัจจุบันใต้ `sdms/` รวมไฟล์ที่ไม่มีรายการในฐานข้อมูล รอบแรกอ่านทั้งหมด รอบถัดไปเปรียบเทียบ key, ETag, ขนาดและเวลาแก้ไขล่าสุด ไฟล์ที่ไม่เปลี่ยนใช้สำเนาเดิม ไฟล์ใหม่หรือเปลี่ยนจะอ่านแบบมีเงื่อนไขและเก็บ Content-Type ด้วย รองรับสูงสุด 64 MiB ต่อไฟล์ สูงกว่าที่ SDMS รับได้ 50 MiB
- ตรวจเอกสารและรูปโปรไฟล์จาก snapshot เดียวกับฐานที่ dump ถ้าขาดหรือขนาดเอกสารไม่ตรง งานจะหยุด การอ่านฐานข้อมูลและ R2 ไม่เป็น transaction เดียวกัน หากมีไฟล์เปลี่ยนระหว่างอ่านให้ตรวจต้นทางแล้วลองใหม่
- อ่านข้อมูลที่เพิ่งส่งกลับมาเทียบ SHA-256 ทุกครั้ง ก่อนเผยแพร่จุดกู้คืนใน `points/` ภายใต้ `sdms-backups/v2/<รหัสชุด>/` ข้อมูล PostgreSQL อยู่ใน `db/` และไฟล์อยู่ใน `objects/` รายละเอียดฐานและชื่อไฟล์ถูกเข้ารหัสด้วย [age](https://pkg.go.dev/filippo.io/age) ดัชนีเปิดเผยเวลาและรหัสอ้างอิงของข้อมูลเข้ารหัสเพื่อให้จัดการอายุโดยไม่ใช้กุญแจส่วนตัว สำเนาที่ใช้ซ้ำต้องตรวจเต็มด้วย `verify` เป็นระยะ
- `prune-preview` แสดงผลโดยไม่ลบ `prune` เก็บทุกจุดใน 30 วันล่าสุด จุดสุดท้ายก่อนช่วงนั้นอีกหนึ่งจุด และจุดล่าสุดของแต่ละเดือนที่มีข้อมูล 12 เดือนล่าสุด การเก็บจุดก่อนช่วงช่วยให้ไฟล์ที่หายไปจากรอบใหม่ยังกู้ได้อย่างน้อย 30 วัน เก็บไฟล์ที่ยังมีการอ้างอิงเสมอ ลบเฉพาะส่วนข้อมูลในชุดสำรองที่หมดการอ้างอิงและมีอายุเกิน 30 วัน ห้ามลบไฟล์ใน `objects/` เอง

## ตรวจและกู้ข้อมูล

ใช้ [.env.backup.example](../.env.backup.example) เป็นตัวอย่าง หากรัน CLI โดยตรง ค่าจาก process จะมาก่อน `.env.backup` และ `.env` กำหนดชื่อ Bucket ต้นทาง, schema, prefix และ recipient ให้ตรงกับตอนสำรอง ใช้ `R2_ACCESS_KEY_ID` และ `R2_SECRET_ACCESS_KEY` สำหรับต้นทางเมื่อเรียก CLI ตรง ใช้ PostgreSQL 17 client หรือ Docker ที่มี `postgres:17-alpine`

```powershell
go run ./cmd/backup check
go run ./cmd/backup list
go run ./cmd/backup verify <ID>
```

แทนที่ `<ID>` ด้วยชื่อจุดกู้คืนจาก `list` ห้ามใช้ผลลัพธ์จากแหล่งที่ไม่ไว้ใจ `verify` ต้องใช้กุญแจส่วนตัวและจะตรวจข้อมูลทุกส่วนพร้อมอ่านฐานด้วย pg_restore โดยไม่เขียนฐานเป้าหมาย

1. เตรียมฐานใหม่ที่ยังไม่มี schema ชื่อเดิม ตั้ง `RESTORE_DATABASE_URL`
2. เตรียม Bucket ส่วนตัวที่สามที่ไม่มีไฟล์ใต้ prefix เดิม ตั้ง `RESTORE_R2_*` ด้วยสิทธิ์ list, get, put
3. ใช้ ID เดียวกันเพื่อกู้ข้อมูลให้ตรงกัน หากผิดพลาดให้หยุดตรวจและใช้ปลายทางว่างก่อนลองใหม่

```powershell
go run ./cmd/backup restore-db <ID>
go run ./cmd/backup restore-r2 <ID>
```

ตรวจจำนวนตาราง เอกสารและรูปจริงก่อนสลับระบบ กำหนด role และสิทธิ์อีกครั้ง ระวัง session และงานลบไฟล์ที่รออยู่ก่อนเริ่ม API บนฐานที่กู้

## ย้ายชุดเดิมออกจาก `backups/`

ชุดเดิมเป็นไฟล์ `.tar.age` ที่รวมฐานข้อมูลกับเอกสารไว้ด้วยกัน งานรายวันจะไม่เขียนไฟล์ใหม่ในโฟลเดอร์นี้ และจะไม่ย้ายหรือลบไฟล์เดิมเอง คำสั่ง `prune` จัดการเฉพาะชุดรายวันใน `v2/` จึงไม่ลบไฟล์รุ่นเดิมบน R2

**ก่อนย้าย** ตรวจว่ามีกุญแจส่วนตัวที่เปิดชุดเดิมได้และเก็บสำเนากุญแจแยกจาก Bucket สำรอง ตั้งค่า `BACKUP_R2_*` ให้ชี้ Bucket แยก และเตรียม `pg_restore` หรือ Docker ตามขั้นตอนด้านบน ใช้ชื่อไฟล์เดียวจาก `backups/` และเรียกคำสั่งจากรากโปรเจกต์

```powershell
Get-ChildItem -LiteralPath .\backups -File -Filter '*.tar.age'
$name = 'sdms-YYYYMMDDTHHMMSS.fffffffffZ.tar.age'  # แทนด้วยชื่อไฟล์จริง
$file = Join-Path .\backups $name
go run ./cmd/backup verify $file
if ($LASTEXITCODE -ne 0) { throw 'Local archive verification failed' }
```

**เมื่อพร้อมส่งข้อมูลขึ้น Cloud เท่านั้น** ใช้ `upload` เพื่ออัปโหลดไฟล์ที่เข้ารหัสแล้ว ขนาดไม่เกิน 5 GiB โปรแกรมไม่เขียนทับ object ชื่อเดิม และอ่านข้อมูลกลับมาเทียบ SHA-256 หากมีสำเนาอยู่แล้ว ให้ข้ามการอัปโหลดไปตรวจชุดที่มีอยู่ได้ทันที

```powershell
go run ./cmd/backup upload $file
```

### ตรวจโดยไม่ลบ

```powershell
go run ./cmd/backup list-legacy
go run ./cmd/backup cleanup-local $name
```

`cleanup-local` รับเฉพาะชื่อไฟล์โดยไม่มีพาธ ตรวจสำเนา R2 ชื่อเดียวกันภายใต้ `BACKUP_R2_PREFIX` โดยถอดรหัสและอ่านข้อมูลจากเครือข่ายในหน่วยความจำ ตรวจฐานข้อมูลด้วย `pg_restore` ตรวจรายการไฟล์และขนาด จากนั้นเทียบ SHA-256 ของไฟล์เข้ารหัสทั้งชุดกับไฟล์ในเครื่อง หากสำเนาหาย เนื้อหาไม่ตรง ไฟล์เปลี่ยนระหว่างตรวจ หรือกุญแจไม่ถูกต้อง โปรแกรมจะหยุดและเก็บไฟล์ในเครื่องไว้

### ลบเฉพาะชุดที่ตรวจผ่าน

เมื่อพร้อมลบจริงให้ใช้คำสั่งด้านล่าง โปรแกรมจะตรวจซ้ำก่อนลบเฉพาะไฟล์ที่ระบุใน `backups/` ไม่ลบโฟลเดอร์ กุญแจกู้คืน หรือไฟล์อื่น และไม่รับ symlink แทนไฟล์ปกติ

```powershell
go run ./cmd/backup cleanup-local $name --apply
```

### กู้คืนหลังย้าย

ใช้ชื่อที่ขึ้นต้นด้วย `r2:` จาก `list-legacy` แทน ID ของชุดรายวันได้โดยตรง ไม่ต้องสร้างไฟล์สำรองในเครื่องอีก ตรวจและเตรียมปลายทางว่างแยกจากระบบจริงตามหัวข้อการกู้คืนก่อนสั่งกู้

```powershell
$archive = "r2:$name"
go run ./cmd/backup verify $archive
if ($LASTEXITCODE -ne 0) { throw 'Cloud archive verification failed' }
go run ./cmd/backup restore-db $archive
if ($LASTEXITCODE -ne 0) { throw 'Database restore failed' }
go run ./cmd/backup restore-r2 $archive
```
