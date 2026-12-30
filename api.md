# SDMS REST API

เอกสารนี้เป็นสัญญา API ฉบับรวมของ SDMS ครอบคลุม API หลัก 57 operations รวมความสามารถแอดมิน ผู้บริหาร หัวหน้าฝ่าย และเครื่องมือส่วนตัวของครู พร้อม request/response และขอบเขตสิทธิ์ตามโค้ดปัจจุบัน

อัปเดตล่าสุด: 11 ธันวาคม 2569 — ตรวจเทียบกับ routes, request/response structs และ response helpers ใน `internal/server`

อ่านตามงานที่ต้องเชื่อมต่อ:

| งาน | รายละเอียด |
|---|---|
| Login และ session | [ระบบและ Authentication](#1-ระบบและ-authentication) |
| หัวข้อและการส่งงาน | [จัดการหัวข้อ](#3-จัดการหัวข้อ), [ส่งคำตอบและตารางคำตอบ](#4-การส่งคำตอบและตารางคำตอบ) |
| หน้าแรกและประวัติส่วนตัว | [หน้าแรกและสถิติ](#6-หน้าแรกและสถิติ), [แฟ้มของฉัน](#7-แฟ้มของฉัน) |
| แอดมิน | [จัดการผู้ใช้](#9-จัดการผู้ใช้สำหรับแอดมิน), [ภาพรวมและประวัติ](#11-ภาพรวมและประวัติสำหรับแอดมิน) |
| ผู้บริหาร | [รายงานผู้บริหารและส่งออก](#12-รายงานสำหรับผู้บริหาร) |
| หัวหน้าฝ่าย | [แดชบอร์ด รายงาน และประวัติของฝ่าย](#13-เครื่องมือสำหรับหัวหน้าฝ่าย) |
| คุณครู / บัญชีส่วนตัว | [โปรไฟล์ รหัสผ่าน ร่าง และแจ้งเตือน](#14-เครื่องมือส่วนตัวสำหรับคุณครู) |

## ข้อมูลทั่วไป

### การเปลี่ยนชื่อรหัสใน API 2.0

ใช้ชื่อรหัสตามข้อมูลที่อ้างถึงทั้ง path, query, multipart, request และ response:

| ข้อมูล | ชื่อรหัส |
|---|---|
| หัวข้อ | `topic_id` |
| ช่องในแบบฟอร์ม | `field_id` |
| ไฟล์อัปโหลดและไฟล์แนบ | `file_id` |
| คำตอบที่ส่งแล้ว | `submission_id` |
| บุคลากร | `user_id` |
| ฝ่าย | `division_id` |
| ปีการศึกษา | `academic_year_id` |
| ร่าง | `draft_id` |
| การแจ้งเตือน | `notification_id` |
| Audit event | `audit_id` |

ชื่อความสัมพันธ์ใช้ `created_by_id`, `uploaded_by_id`, `actor_id`, `target_id` และรายการผู้ต้องส่งใช้ `assignee_ids` ค่ารหัสยังเป็น UUID string เหมือนเดิม ตัวอย่างเช่น `POST /uploads` รับ `topic_id`, `field_id`, `file` และคืน `data.file_id`; การแก้ช่องเดิมส่ง `fields[].field_id`

การเปลี่ยนนี้เป็น breaking change: client ต้องอ่านและส่งชื่อใหม่ตาม OpenAPI 2.0 ไม่ส่งชื่อเก่าปะปนกัน ชื่อคอลัมน์ PostgreSQL เดิมยังคงอยู่ผ่าน GORM column mapping จึงไม่ต้องเปลี่ยนชนิดรหัสหรือย้ายข้อมูลฐานข้อมูลเพื่อใช้โค้ดชุดนี้

- Base URL สำหรับ local development ตามค่า default: `http://localhost:8081/api`
- บน Cloudflare ให้เรียก `https://school-sdms-th.com/api` ผ่าน Route `school-sdms-th.com/api/*` ของ `sdms-backend` ซึ่งจัดการใน Cloudflare Dashboard โดย `wrangler.jsonc` กำหนดให้ปิด `workers.dev` และ Preview URLs
- ใช้ HTTPS ตั้งแต่คำขอแรก โดยเฉพาะการเข้าสู่ระบบและอัปโหลดไฟล์ หาก HTTP มาถึง Worker จะตอบ `403` พร้อมข้อความ `HTTPS required` ก่อนเรียก Container หาก Cloudflare เปลี่ยนเส้นทางก่อนถึง Worker อาจได้รับ `301` แทน
- Swagger UI: `http://localhost:8081/api/docs`
- OpenAPI 3.0 YAML: `http://localhost:8081/api/openapi.yaml`
- บน Cloudflare ใช้ path `/api/docs` และ `/api/openapi.yaml` ต่อจากโดเมนเดียวกับ API
- Path ของ endpoint ในเอกสารนี้ไม่รวม prefix `/api` เช่น `GET /me` เรียกจริงที่ `GET /api/me`
- Authentication ใช้ JWT ใน session cookie ชื่อ `sdms_session`
- Request และ response ปกติใช้ `application/json; charset=utf-8`
- UUID ส่งเป็น JSON string ตามรูปแบบ UUID
- วันที่ใช้รูปแบบ `YYYY-MM-DD` (ค.ศ.)
- วันเวลาใช้รูปแบบ RFC 3339 เช่น `2026-11-07T08:00:00Z`
- การตัดสินกำหนดส่งใช้วันที่ตามเขตเวลา `Asia/Bangkok` และถือว่าส่งทันจนจบวันกำหนดส่ง
- Array ที่ไม่มีข้อมูลจะคืนเป็น `[]` และค่าที่ไม่มีจะคืนเป็น `null` เว้นแต่ระบุไว้เป็นอย่างอื่น
- ตัวอย่างที่ใช้ `{}` แทน object แบบย่อ ให้ดู schema เต็มของ object นั้นจากหัวข้อก่อนหน้า; response จริงจะคืน property ครบ ไม่ได้คืน object ว่าง
- ตัวอย่าง JSON response ของ endpoint ด้านล่างแสดง envelope เต็ม ส่วนตัวอย่างในหัวข้อ Object ที่ใช้ร่วมกันแสดงเฉพาะตัว object

ตัวอย่างเรียก API หลัง login ด้วย `curl`:

```bash
curl -c cookies.txt \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"sdms-admin!"}' \
  http://localhost:8081/api/auth/login

curl -b cookies.txt http://localhost:8081/api/me
```

## Authentication และสิทธิ์

ยกเว้น `GET /health`, `POST /auth/login`, `POST /auth/logout` และหน้าเอกสาร `GET /docs`, `GET /openapi.yaml` ทุก endpoint ต้องส่ง session cookie ที่ยังใช้งานได้

คุกกี้ `sdms_session` เก็บ JWT ที่ลงลายเซ็น HS256 ใช้ `HttpOnly`, path `/` และ `SameSite=Lax` บน Cloudflare เปิด `Secure=true` ใน Worker การล็อกอินส่ง JWT ผ่าน `Set-Cookie` เท่านั้น ให้ browser ส่งคุกกี้และอ่าน profile จาก `GET /me`

API ตรวจลายเซ็นและอายุ JWT พร้อมตรวจ session และสิทธิ์ปัจจุบันในฐานข้อมูลทุกครั้ง หาก JWT ไม่ถูกต้อง หมดอายุ หรือ session ถูกยกเลิก จะตอบ `401` หากเข้าสู่ระบบแล้วแต่สิทธิ์ไม่พอจะตอบ `403` เมื่ออัปเกรดจากคุกกี้รุ่นเดิมให้เข้าสู่ระบบใหม่

| คำที่ใช้ในเอกสาร | สิทธิ์ |
| --- | --- |
| ผู้ใช้ | บัญชีที่ login สำเร็จ |
| ผู้ได้รับมอบหมาย | บัญชีที่มีรายการใน `topic_assignees` ของหัวข้อนั้น; การส่งงานและร่างไม่อนุญาตบัญชีแอดมิน |
| ผู้บริหาร | บัญชีที่มี `is_exec = true` |
| หัวหน้าฝ่ายนั้น | บัญชีที่ถูกตั้งเป็นหัวหน้าของฝ่ายที่ endpoint หรือหัวข้อระบุ |
| ผู้แก้หัวข้อ | แอดมิน, หัวหน้าฝ่ายเจ้าของหัวข้อ หรือผู้สร้างหัวข้อ |
| ผู้จัดการฝ่าย | แอดมิน หรือหัวหน้าฝ่ายนั้น |
| ผู้ดูคำตอบลับทั้งหมด | ผู้บริหาร, หัวหน้าฝ่ายเจ้าของหัวข้อ หรือผู้สร้างหัวข้อ |
| แอดมิน | บัญชีที่มี `is_admin = true` |

หมายเหตุ: แอดมินเป็นสิทธิ์ดูแลระบบ ไม่ได้ทำให้เห็นข้อมูลลับหรือสถิติฝ่ายโดยอัตโนมัติ เว้นแต่ endpoint นั้นกำหนดสิทธิ์แอดมินไว้โดยตรงหรือบัญชีมีบทบาทด้านเนื้อหาร่วมด้วย

## รูปแบบ response

JSON success ทุก endpoint ใช้ HTTP `200 OK` รวมทั้ง create, update, delete, upload และ import; ค่า `status` ที่ระดับบนสุดตรงกับ HTTP status เสมอ

| Field | Success มีข้อมูล | Success ไม่มีข้อมูล | Error |
| --- | --- | --- | --- |
| `status` | `200` | `200` | HTTP status ของ error |
| `data` | object, array หรือค่าที่ API คืน | ไม่มี property นี้ | ไม่มี property นี้ |
| `message` | `"success"` | `"success"` | ข้อความอธิบาย error |

JSON response ที่สำเร็จและมีข้อมูล:

```json
{
  "status": 200,
  "data": {},
  "message": "success"
}
```

JSON response ที่สำเร็จแต่ไม่มีข้อมูล เช่น login, logout, reset password และ delete:

```json
{
  "status": 200,
  "message": "success"
}
```

ทุก error เป็น JSON รูปแบบเดียวกัน โดย `status` ใน body ตรงกับ HTTP status:

```json
{
  "status": 400,
  "message": "at least one assignee is required"
}
```

error response ไม่มี `code`, `details` หรือ `data` ให้ใช้ HTTP status จัดการประเภทความผิดพลาด และใช้ `message` แสดงข้อความจาก server

`data.status`, `data.submission.status` หรือ status ภายในรายการเป็นสถานะทางธุรกิจ เช่น `staged`, `submitted`, `late`, `pending` ซึ่งต่างจาก `status` ที่ระดับบนสุด

endpoint ดาวน์โหลดไฟล์, ZIP, CSV/XLSX template และหน้าเอกสารตอบตาม Content-Type ของแต่ละรายการโดยไม่มี JSON envelope; หาก handler ของ API ตอบ error จะใช้ JSON error pattern ข้างต้น

| HTTP | ความหมาย |
| --- | --- |
| `400` | body, path หรือ query ไม่ถูกต้อง |
| `401` | ไม่มี session, session หมดอายุ หรือ login ไม่สำเร็จ |
| `403` | login แล้วแต่ไม่มีสิทธิ์ |
| `404` | ไม่พบข้อมูล |
| `405` | HTTP method ไม่รองรับสำหรับ path ที่เรียก |
| `409` | สถานะปัจจุบันไม่อนุญาตให้ทำรายการ |
| `413` | request หรือไฟล์ใหญ่เกินกำหนด |
| `429` | พักการเข้าสู่ระบบชั่วคราว ดูเวลาที่ต้องรอจาก `Retry-After` |
| `500` | ข้อผิดพลาดภายในระบบ |
| `503` | service ของ endpoint ยังไม่พร้อม |

## สรุป endpoint ทั้งหมด

### ระบบและบัญชี — 10 operations

| Method | Path | สิทธิ์ | ผลลัพธ์หลัก |
| --- | --- | --- | --- |
| `GET` | `/health` | สาธารณะ | สถานะ API |
| `POST` | `/auth/login` | สาธารณะ | สร้าง session cookie |
| `POST` | `/auth/logout` | สาธารณะ | ยกเลิก session และ cookie |
| `GET` | `/me` | ผู้ใช้ | profile ของผู้ใช้ปัจจุบัน |
| `PATCH` | `/me` | ผู้ใช้ | แก้คำนำหน้า ชื่อ และนามสกุลของตน |
| `PUT` | `/me/avatar` | ผู้ใช้ | เพิ่มหรือเปลี่ยนรูปโปรไฟล์ของตน |
| `GET` | `/me/avatar` | ผู้ใช้ | ดูรูปโปรไฟล์ของตน |
| `GET` | `/users/{user_id}/avatar` | ผู้ใช้ | ดูรูปบุคลากรตามสิทธิ์ |
| `DELETE` | `/me/avatar` | ผู้ใช้ | ลบรูปโปรไฟล์ของตน |
| `POST` | `/me/password` | ผู้ใช้ | เปลี่ยนรหัสผ่านพร้อมยกเลิกทุก session |
| `GET` | `/me/notifications` | ผู้ใช้ | การแจ้งเตือนในระบบของตน |
| `POST` | `/me/notifications/{notification_id}/read` | ผู้ใช้ | ทำเครื่องหมายการแจ้งเตือนของตนว่าอ่านแล้ว |
| `GET` | `/users` | ผู้ใช้ | directory บุคลากรที่เปิดใช้งาน |
| `GET` | `/years` | ผู้ใช้ | รายการปีการศึกษา |

### หัวข้อ การส่งงาน และไฟล์ — 18 operations

| Method | Path | สิทธิ์ | ผลลัพธ์หลัก |
| --- | --- | --- | --- |
| `GET` | `/divisions` | ผู้ใช้ | รายการฝ่าย |
| `GET` | `/divisions/{code}/topics` | ผู้ใช้ | รายการหัวข้อของฝ่าย |
| `POST` | `/topics` | ผู้จัดการฝ่าย | สร้างหัวข้อ |
| `PATCH` | `/topics/{topic_id}` | ผู้แก้หัวข้อ | แก้หัวข้อ |
| `POST` | `/topics/{topic_id}/close` | ผู้แก้หัวข้อ | ปิดรับคำตอบ |
| `POST` | `/topics/{topic_id}/reopen` | ผู้แก้หัวข้อ | เปิดรับคำตอบอีกครั้ง |
| `DELETE` | `/topics/{topic_id}` | ผู้แก้หัวข้อ | ลบหัวข้อที่ยังไม่มีคำตอบ |
| `GET` | `/topics/{topic_id}` | ผู้ใช้ตาม scope | รายละเอียดหัวข้อและตารางคำตอบ |
| `GET` | `/topics/{topic_id}/pending-names` | ผู้บริหาร/ผู้แก้หัวข้อ | รายชื่อผู้ที่ยังไม่ส่ง |
| `GET` | `/me/pending` | ผู้ใช้ | หัวข้อเปิดที่ตนยังไม่ส่ง |
| `GET` | `/topics/{topic_id}/my-submission` | ผู้ใช้ | แบบฟอร์มและคำตอบของตน |
| `PUT` | `/topics/{topic_id}/my-submission` | ผู้ที่ถูกกำหนด | สร้างหรือแก้คำตอบ |
| `GET` | `/topics/{topic_id}/my-draft` | ผู้ได้รับมอบหมาย | อ่านร่างส่วนตัว |
| `PUT` | `/topics/{topic_id}/my-draft` | ผู้ได้รับมอบหมาย | บันทึกร่างระหว่างเปิดรับ |
| `DELETE` | `/topics/{topic_id}/my-draft` | ผู้ได้รับมอบหมาย | ล้างร่างโดยไม่ลบคำตอบจริง |
| `POST` | `/uploads` | ผู้ที่ถูกกำหนด | อัปโหลดไฟล์แบบ staged |
| `DELETE` | `/uploads/{file_id}` | เจ้าของไฟล์ staged | ลบไฟล์ที่ยังไม่ attached และไม่ได้จองในร่าง |
| `GET` | `/files/{file_id}` | ผู้ใช้ตาม scope | ดาวน์โหลดไฟล์ attached หรือไฟล์ร่างของตน |

### หน้าแรก รายงาน แฟ้ม และค้นหา — 11 operations

| Method | Path | สิทธิ์ | ผลลัพธ์หลัก |
| --- | --- | --- | --- |
| `GET` | `/home` | ผู้ใช้ | dashboard ส่วนตัวและภาพรวมตามสิทธิ์ |
| `GET` | `/divisions/{code}/stats` | ผู้บริหาร/หัวหน้าฝ่าย | สถิติฝ่าย |
| `GET` | `/divisions/{code}/dashboard` | ผู้บริหาร/หัวหน้าฝ่ายนั้น | ติดตามงานใกล้ครบกำหนดและงานค้าง |
| `GET` | `/divisions/{code}/audit-logs` | ผู้บริหาร/หัวหน้าฝ่ายนั้น | ประวัติเปลี่ยนแปลงหัวข้อของฝ่าย |
| `GET` | `/divisions/{code}/reports` | ผู้บริหาร/หัวหน้าฝ่ายนั้น | รายงานย้อนหลังเฉพาะฝ่าย |
| `GET` | `/divisions/{code}/reports/export` | ผู้บริหาร/หัวหน้าฝ่ายนั้น | ส่งออกรายงานฝ่าย Excel/PDF |
| `GET` | `/executive/reports` | ผู้บริหาร | รายงานย้อนหลังและเปรียบเทียบแต่ละฝ่าย |
| `GET` | `/executive/reports/export` | ผู้บริหาร | ส่งออกรายงาน Excel/PDF |
| `GET` | `/me/submissions` | ผู้ใช้ | ประวัติการส่งของตน |
| `GET` | `/me/files.zip` | ผู้ใช้ | ดาวน์โหลดไฟล์ของตนเป็น ZIP |
| `GET` | `/search` | ผู้ใช้ | ค้นหัวข้อและคำตอบตาม scope |

### งานแอดมิน — 14 operations

| Method | Path | ผลลัพธ์หลัก |
| --- | --- | --- |
| `GET` | `/admin/overview` | จำนวนผู้ใช้ หัวข้อ และพื้นที่ไฟล์ |
| `GET` | `/admin/audit-logs` | ประวัติการเปลี่ยนแปลงพร้อมตัวกรองและ cursor |
| `GET` | `/admin/users` | รายการผู้ใช้ทั้งหมด |
| `POST` | `/admin/users` | สร้างผู้ใช้ |
| `PATCH` | `/admin/users/{user_id}` | แก้หรือเปิด/ปิดผู้ใช้ |
| `POST` | `/admin/users/{user_id}/password` | ตั้งรหัสผ่านใหม่ |
| `POST` | `/admin/users/import` | นำเข้าผู้ใช้จาก CSV/XLSX |
| `GET` | `/admin/users/import/template.csv` | ดาวน์โหลด CSV template |
| `GET` | `/admin/users/import/template.xlsx` | ดาวน์โหลด XLSX template |
| `GET` | `/admin/divisions` | รายการฝ่ายพร้อมหัวหน้า |
| `PUT` | `/admin/divisions/{code}/head` | ตั้งหัวหน้าฝ่าย |
| `GET` | `/admin/years` | รายการปีพร้อมจำนวนหัวข้อ |
| `POST` | `/admin/years` | สร้างปีการศึกษา |
| `POST` | `/admin/years/{year}/current` | ตั้งปี/ภาคเรียนปัจจุบัน |

ทุก endpoint ในกลุ่ม `/admin` ต้องเป็นแอดมิน

### เอกสาร API

สอง route นี้แยกจาก API หลัก 57 operations และไม่ต้อง login

| Method | Path | Content-Type | ผลลัพธ์ |
| --- | --- | --- | --- |
| `GET` | `/docs` | `text/html` | Swagger UI |
| `GET` | `/openapi.yaml` | `application/yaml` | OpenAPI 3.0.3 contract |

ใช้ `POST /auth/login` ใน Swagger UI เพื่อรับ session cookie ก่อนทดลอง protected endpoints บน origin เดียวกัน

OpenAPI ถูก embed ในไบนารี การแก้ `internal/server/openapi.yaml` จะปรากฏบน `/docs` และ `/openapi.yaml` หลัง build และเริ่ม API ใหม่ browser อาจ cache เอกสารไว้ได้ 300 วินาที ให้ reload เมื่อยังเห็นเวอร์ชันเก่า

## Object ที่ใช้ร่วมกัน

### Division

```json
{
  "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
  "code": "aca",
  "name": "ฝ่ายวิชาการ",
  "short_name": "วิชาการ"
}
```

บาง endpoint เพิ่ม `sort_order` ใน object นี้

### Topic

```json
{
  "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
  "division": {
    "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
    "code": "aca",
    "name": "ฝ่ายวิชาการ",
    "short_name": "วิชาการ"
  },
  "academic_year": {
    "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
    "year": 2569
  },
  "semester": 1,
  "title": "รายงานผลการดำเนินงานประจำเดือน",
  "due_date": "2026-11-30",
  "is_open": true,
  "is_secret": false,
  "created_by_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004",
  "fields": [
    {
      "field_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40003",
      "position": 1,
      "type": "text",
      "label": "ชื่อกิจกรรม",
      "required": true,
      "options": []
    }
  ],
  "assignee_count": 2,
  "assignee_ids": [
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb30008"
  ],
  "closed_at": null,
  "created_at": "2026-11-07T08:00:00Z",
  "updated_at": "2026-11-07T08:00:00Z"
}
```

`assignee_ids` จะมีใน response ของ endpoint จัดการหัวข้อ และใน `GET /topics/{topic_id}` เฉพาะเมื่อผู้เรียกมีสิทธิ์แก้หัวข้อ ผู้ใช้ทั่วไปจะไม่เห็น property นี้ แต่ยังเห็น `assignee_count`

### ชนิดของ field และค่าใน submission

`values` เป็น object ที่ใช้ UUID ของ field เป็น key

| `type` | ค่าใน JSON | กฎหลัก |
| --- | --- | --- |
| `text` | string | ไม่เกิน 500 ตัวอักษร |
| `para` | string | ไม่เกิน 5,000 ตัวอักษร |
| `num` | number | รองรับทศนิยม |
| `date` | string `YYYY-MM-DD` | ต้องเป็นวันที่จริง |
| `choice` | string | ต้องตรงกับค่าใน `options` |
| `multichoice` | array ของ string | เลือกได้หลายข้อ ทุกค่าต้องอยู่ใน `options` และไม่ซ้ำกัน |
| `file` | array ของ file UUID | ไฟล์ต้องเป็น staged/attached ของผู้ส่ง หัวข้อ และ field เดียวกัน |
| `link` | string ของ URL | HTTP/HTTPS แบบเต็ม ไม่เกิน 2,048 ตัวอักษร ห้ามมี credentials ช่องว่าง หรือ control characters |

สร้างช่องเลือกได้หลายข้อใน `fields` เช่น `{"position":1,"type":"multichoice","label":"ระดับชั้นที่สอน","required":true,"options":["ม.1","ม.2","ม.3"]}` แล้วส่งคำตอบเป็น array ใน `values` ของ `field_id` นั้นทั้งใน `my-draft` และ `my-submission` แม้เลือกข้อเดียวก็ส่ง `["ม.1"]` ระบบตัดช่องว่างหัวท้ายแต่ละค่า ตรวจตัวพิมพ์ให้ตรงกับตัวเลือก และเก็บตามลำดับที่ส่ง

เมื่อส่งจริง ช่อง `multichoice` ที่กำหนด `required: true` ต้องเลือกอย่างน้อย 1 ข้อ หากเป็นร่างหรือช่องไม่บังคับ สามารถเว้น key ส่ง `null` หรือส่ง `[]` เพื่อไม่บันทึกคำตอบช่องนั้นได้ หากส่งค่าเดียวแบบ string ค่าซ้ำ หรือค่าที่ไม่มีในตัวเลือก ระบบตอบ HTTP 400 พร้อมระบุช่องที่ผิด

ช่อง `link` ใช้แนบ Google Drive, Google Docs, ลิงก์โฟลเดอร์ หรือแหล่งอื่นโดยไม่อัปโหลดไฟล์เข้า R2 ระบบบันทึกเฉพาะ URL ตัดช่องว่างหัวท้าย และคง query string/fragment ไว้ ไม่ดึงไฟล์ ไม่ตรวจว่าปลายทางเข้าถึงได้จริง และไม่สร้างรายการใน `files` สิทธิ์ดู URL ใช้สิทธิ์คำตอบเดิม แต่สิทธิ์เปิดไฟล์ต้องตั้งที่บริการต้นทางเอง ลิงก์ที่หมดอายุหรือถูกลบจะเปิดไม่ได้ และไฟล์จากลิงก์จะไม่ถูกรวมใน ZIP

สร้างช่องใน `fields` ด้วย `{"position": 1, "type": "link", "label": "ลิงก์หลักฐาน Google Drive", "required": true}` จากนั้นส่ง URL เป็น string ใน `values` ของ UUID ช่องนั้น ใช้ได้ทั้ง `my-draft` และ `my-submission`; หากต้องการหลายลิงก์ให้สร้างหลายช่อง `link` ช่อง `file` ยังคงรับ UUID ของไฟล์อัปโหลดเท่านั้น หากฟอร์มมีทั้งสองชนิดและตั้ง `required: true` ทั้งคู่ ผู้ส่งต้องกรอกทั้งสองช่อง

ตัวอย่าง:

```json
{
  "values": {
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b0": "PLC ชุมชนการเรียนรู้ทางวิชาชีพ",
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b1": 12.5,
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b2": "2026-11-20",
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b3": "ม.2",
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b4": [
      "0199d16f-4f09-7c20-8cc7-e8c3363ea1b5"
    ],
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b6": "https://drive.google.com/file/d/example/view?usp=sharing",
    "0199d16f-4f09-7c20-8cc7-e8c3363ea1b7": ["ม.1", "ม.2"]
  }
}
```

### สถานะการส่ง

| Status | ความหมาย |
| --- | --- |
| `submitted` | ส่งแล้วภายในวันกำหนด |
| `late` | ส่งครั้งแรกหลังวันกำหนด |
| `pending` | ยังไม่ส่ง หัวข้อเปิด และยังไม่เลยกำหนด |
| `overdue` | ยังไม่ส่ง หัวข้อเปิด และเลยกำหนด |
| `not_submitted` | ยังไม่ส่งและหัวข้อปิดแล้ว |

## 1. ระบบและ Authentication

### `GET /health`

ไม่ต้อง login

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "status": "ok"
  },
  "message": "success"
}
```

### `POST /auth/login`

Request:

```json
{
  "username": "teacher.one",
  "password": "safe-password"
}
```

รองรับทั้ง JSON และ form body เมื่อสำเร็จ server จะตั้ง HttpOnly session cookie

Response `200 OK`:

```json
{
  "status": 200,
  "message": "success"
}
```

ข้อมูลไม่ครบตอบ `400` หากชื่อผู้ใช้หรือรหัสผ่านไม่ถูกต้องตอบ `401` เมื่อถึงขีดจำกัดตอบ `429` พร้อม `{"status":429,"message":"Too many login attempts"}` และ `Cache-Control: no-store` โดยไม่ตั้งคุกกี้ใหม่

- `Retry-After` ระบุจำนวนวินาทีที่ต้องรอ หน้าเว็บนับถอยหลังตามค่านี้
- `X-RateLimit-Scope: username` นับชื่อผู้ใช้หลังตัดช่องว่างหัวท้ายและแปลงเป็นตัวพิมพ์เล็ก รวมชื่อที่ไม่มีบัญชี ครั้งที่ 5 ที่ผิดในช่วง 15 นาทีล่าสุดเริ่มพัก 15 นาที การลองระหว่างพักไม่ต่อเวลา เข้าสู่ระบบสำเร็จล้างประวัติความผิดพลาดของชื่อนั้น หากมีคำขอชื่อเดียวกันอยู่ระหว่างตรวจ ให้ลองใหม่ใน 1 วินาที
- `X-RateLimit-Scope: ip` เมื่อมีคำขอไม่สำเร็จ 30 ครั้งจาก IP เดียวกันในรอบ 1 นาที คำขอถัดไปจะต้องรอจนสิ้นรอบ ตัวนับนี้แยกตาม process และคืนโควตาเมื่อเข้าสู่ระบบสำเร็จ

### `POST /auth/logout`

ยกเลิก session ฝั่ง server ถ้ามี และล้าง session cookie

Response `200 OK`:

```json
{
  "status": 200,
  "message": "success"
}
```

### `GET /me`

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
    "username": "teacher.one",
    "prefix": "นาง",
    "first_name": "สมหญิง",
    "last_name": "ใจดี",
    "full_name": "นางสมหญิง ใจดี",
    "avatar_url": null,
    "role": "division_head",
    "is_exec": false,
    "is_admin": false,
    "divisions": [
      {
        "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
        "code": "aca",
        "name": "ฝ่ายวิชาการ",
        "short_name": "วิชาการ"
      },
      {
        "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30002",
        "code": "bud",
        "name": "ฝ่ายงบประมาณ",
        "short_name": "งบประมาณ"
      },
      {
        "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30003",
        "code": "per",
        "name": "ฝ่ายบุคคล",
        "short_name": "บุคคล"
      },
      {
        "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004",
        "code": "gen",
        "name": "ฝ่ายทั่วไป",
        "short_name": "ทั่วไป"
      }
    ],
    "head_divisions": []
  },
  "message": "success"
}
```

`role` เป็นบทบาทหลักที่มีลำดับ `admin` > `executive` > `division_head` > `teacher` ส่วนบทบาทอื่นยังตรวจได้จาก flag และ `head_divisions`; `divisions` เป็นรายการทุกฝ่ายเหมือนกันสำหรับผู้ใช้ทุกคน เพราะไม่มี membership รายบุคคล

## 2. Directory ฝ่าย และปีการศึกษา

### `GET /users/{user_id}/avatar`

ใช้ค่า `avatar_url` ที่ได้จาก API เป็น `src` ของรูปบน origin ของ API พร้อม session cookie ลิงก์ระบุเจ้าของรูปด้วย `user_id` และค่า `v` จะเปลี่ยนเมื่อเปลี่ยนรูป ถ้าไม่มีรูปหรือไม่มีสิทธิ์ดูรูป ค่า `avatar_url` เป็น `null`

| Endpoint | ตำแหน่งใน response |
|---|---|
| `GET /users` และ `GET /admin/users` | `data[].avatar_url` |
| `GET /topics/{topic_id}` | `data.rows[].user.avatar_url` |
| `GET /search` | `data.items[].submitted_by.avatar_url` |

เมื่อเปิดลิงก์สำเร็จจะได้ไฟล์ PNG แบบ inline หากไม่มี session จะได้ `401` หากไม่พบผู้ใช้หรือรูปจะได้ `404` เฉพาะแอดมินดูรูปของบัญชีที่ปิดใช้งานได้ ผู้ใช้อื่นจะได้ `404` การเปลี่ยนและลบรูปยังทำได้เฉพาะเจ้าของผ่าน `/me/avatar`

### `GET /users`

คืนเฉพาะผู้ใช้ที่เปิดใช้งาน เหมาะสำหรับตัวเลือกผู้ต้องส่งและตัวกรอง `by` โดยไม่เปิดเผย username, บทบาท หรือสถานะแอดมิน

Response `200 OK`:

```json
{
  "status": 200,
  "data": [
    {
      "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
      "prefix": "นาง",
      "first_name": "สมหญิง",
      "last_name": "ใจดี",
      "full_name": "นางสมหญิง ใจดี",
      "avatar_url": "/api/users/0199d6d0-bec9-7aa0-b2d8-96dc6fb30007/avatar?v=4ef0c30beba82ce1",
      "divisions": [
        {
          "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
          "code": "aca",
          "name": "ฝ่ายวิชาการ",
          "short_name": "วิชาการ"
        },
        {
          "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30002",
          "code": "bud",
          "name": "ฝ่ายงบประมาณ",
          "short_name": "งบประมาณ"
        },
        {
          "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30003",
          "code": "per",
          "name": "ฝ่ายบุคคล",
          "short_name": "บุคคล"
        },
        {
          "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004",
          "code": "gen",
          "name": "ฝ่ายทั่วไป",
          "short_name": "ทั่วไป"
        }
      ],
      "is_topic_assignee_eligible": true
    }
  ],
  "message": "success"
}
```

บัญชีที่เปิดใช้งานและไม่ใช่แอดมินมี `is_topic_assignee_eligible: true` รวมทั้งหัวหน้าฝ่ายและผู้บริหาร ส่วนแอดมินมีค่า `false` แม้มีสิทธิ์ผู้บริหารด้วย ให้ใช้ flag นี้กรองตัวเลือกผู้ต้องส่ง การเลือกไม่ต้องกรองตามฝ่าย และ Backend จะตรวจว่าบัญชียังเปิดใช้งานและไม่ใช่แอดมินเมื่อบันทึก

### `GET /years`

Response `200 OK`:

```json
{
  "status": 200,
  "data": [
    {
      "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
      "year": 2569,
      "is_current": true,
      "current_semester": 1
    }
  ],
  "message": "success"
}
```

เรียงจากปีล่าสุดไปเก่าสุด

### `GET /divisions`

Response `200 OK`: `data` เป็น array ของ Division ที่มี `sort_order` และเรียงตามค่านี้

```json
{
  "status": 200,
  "data": [
    {
      "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
      "code": "aca",
      "name": "ฝ่ายวิชาการ",
      "short_name": "วิชาการ",
      "sort_order": 1
    }
  ],
  "message": "success"
}
```

### `GET /divisions/{code}/topics`

Query:

| ชื่อ | Required | ความหมาย |
| --- | --- | --- |
| `year` | ไม่ | ปี พ.ศ. ถ้าไม่ส่งจะใช้ปีปัจจุบัน |

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "division": {
      "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
      "code": "aca",
      "name": "ฝ่ายวิชาการ",
      "short_name": "วิชาการ",
      "sort_order": 1
    },
    "academic_year": {
      "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
      "year": 2569,
      "is_current": true
    },
    "topics": [
      {
        "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
        "semester": 1,
        "title": "รายงานประจำเดือน",
        "due_date": "2026-11-30",
        "is_open": true,
        "is_secret": false,
        "created_by_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004",
        "submitted_count": 1,
        "assignee_count": 2,
        "is_assigned": true,
        "my_status": "pending",
        "my_submitted_at": null,
        "closed_at": null,
        "created_at": "2026-11-07T08:00:00Z",
        "updated_at": "2026-11-07T08:00:00Z"
      }
    ]
  },
  "message": "success"
}
```

ผู้ที่ไม่อยู่ในรายชื่อผู้ต้องส่งจะได้ `is_assigned: false`, `my_status: null` และ `my_submitted_at: null`

## 3. จัดการหัวข้อ

### `POST /topics`

ผู้เรียกต้องเป็นแอดมินหรือหัวหน้าฝ่ายที่ตรงกับ `division_id`

Request:

```json
{
  "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
  "title": "รายงานผลการดำเนินงานประจำเดือน",
  "due_date": "2026-11-30",
  "is_secret": false,
  "assignee_ids": [
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb30008"
  ],
  "fields": [
    {
      "position": 1,
      "type": "text",
      "label": "ชื่อกิจกรรม",
      "required": true,
      "options": []
    },
    {
      "position": 2,
      "type": "file",
      "label": "หลักฐาน",
      "required": false,
      "options": []
    }
  ]
}
```

กฎสำคัญ:

- `title` ยาวไม่เกิน 200 ตัวอักษร
- ต้องมี field 1-100 ช่อง; label ยาวไม่เกิน 120 ตัวอักษรและ position ห้ามซ้ำ
- `required` มีค่าเริ่มต้นเป็น `true`
- `choice` และ `multichoice` ต้องมีตัวเลือก 2–100 ค่า แต่ละค่าไม่เกิน 120 ตัวอักษร ห้ามซ้ำกันเมื่อตัดช่องว่างหัวท้ายและไม่สนตัวพิมพ์เล็กใหญ่
- `assignee_ids` ต้องมีอย่างน้อย 1 UUID และห้ามซ้ำ
- ผู้ต้องส่งที่เลือกต้องเป็นบัญชีที่เปิดใช้งานและไม่ใช่แอดมิน โดยเลือกหัวหน้าฝ่ายและผู้บริหารได้
- หากไม่ส่ง `assignee_ids` ระบบเลือกบัญชีที่เปิดใช้งานทั้งหมด ยกเว้นแอดมิน
- ปีและภาคเรียนมาจากปีการศึกษาปัจจุบัน

Response `200 OK`: `data` เป็น Topic พร้อม `assignee_ids`

```json
{
  "status": 200,
  "data": {
    "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
    "division": {
      "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
      "code": "aca",
      "name": "ฝ่ายวิชาการ",
      "short_name": "วิชาการ"
    },
    "academic_year": {
      "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
      "year": 2569
    },
    "semester": 1,
    "title": "รายงานผลการดำเนินงานประจำเดือน",
    "due_date": "2026-11-30",
    "is_open": true,
    "is_secret": false,
    "created_by_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004",
    "fields": [
      {
        "field_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40003",
        "position": 1,
        "type": "text",
        "label": "ชื่อกิจกรรม",
        "required": true,
        "options": []
      }
    ],
    "assignee_count": 2,
    "assignee_ids": [
      "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
      "0199d6d0-bec9-7aa0-b2d8-96dc6fb30008"
    ],
    "closed_at": null,
    "created_at": "2026-11-07T08:00:00Z",
    "updated_at": "2026-11-07T08:00:00Z"
  },
  "message": "success"
}
```

กรณีผิดพลาดที่สำคัญ: ไม่พบฝ่ายหรือปีปัจจุบัน, ระบบไม่มีบัญชีที่เปิดใช้งาน หรือข้อมูลไม่ผ่าน validation

### `PATCH /topics/{topic_id}`

ส่งเฉพาะ property ที่ต้องแก้ได้:

```json
{
  "title": "รายงานฉบับแก้ไข",
  "due_date": "2026-12-15",
  "is_secret": true,
  "assignee_ids": [
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007"
  ]
}
```

- ต้องส่งอย่างน้อยหนึ่งใน `title`, `due_date`, `is_secret`, `fields`, `assignee_ids`
- `assignee_ids` เป็นรายชื่อฉบับเต็ม: UUID ที่หายไปจะถูกถอด และ UUID ใหม่จะถูกเพิ่ม
- UUID ที่เพิ่มใหม่ต้องเป็นบัญชีที่เปิดใช้งาน ส่วนผู้ที่อยู่ในรายชื่อเดิมสามารถคงไว้ได้แม้ถูกปิดบัญชีภายหลัง
- ถอดผู้ที่มี submission แล้วไม่ได้และตอบ `409`
- ถ้าไม่ส่ง `assignee_ids` รายชื่อเดิมจะไม่เปลี่ยน
- ถ้าส่ง `fields` ต้องส่งฟอร์มฉบับเต็ม ช่องเดิมต้องมี `uuid`; ช่องใหม่ไม่ส่ง `uuid`; ช่องเดิมที่ไม่อยู่ในรายการจะถูกลบหรือซ่อนหากมีคำตอบแล้ว
- เปลี่ยน `type` ของ field หลังมี submission ไม่ได้และตอบ `409`
- ช่องเดิมที่ไม่ส่ง `required` จะคงค่าเดิม ช่องใหม่ใช้ `true`

Response `200 OK` ใช้ envelope เดียวกับการสร้างหัวข้อ โดย `data` เป็น Topic ล่าสุดพร้อม `assignee_ids`

### `POST /topics/{topic_id}/close`

ไม่ใช้ request body ปิดรับคำตอบและตอบ `200 OK` ใน success envelope โดย `data` เป็น Topic ล่าสุดที่มี `is_open: false` และเวลาปิดใน `closed_at`

### `POST /topics/{topic_id}/reopen`

ไม่ใช้ request body เปิดรับคำตอบอีกครั้งและตอบ `200 OK` ใน success envelope โดย `data` เป็น Topic ล่าสุดที่มี `is_open: true`; ค่า `closed_at` ยังคงเวลาปิดล่าสุด

### `DELETE /topics/{topic_id}`

Response `200 OK` ใช้ success envelope แบบไม่มี `data`; หัวข้อที่มี submission แล้วลบไม่ได้และตอบ `409`

```json
{
  "status": 200,
  "message": "success"
}
```

## 4. การส่งคำตอบและตารางคำตอบ

### `GET /me/pending`

คืนหัวข้อที่เปิดรับ ซึ่งผู้ใช้ถูกกำหนดให้ส่งแต่ยังไม่มี submission เรียงตามกำหนดส่ง

Response `200 OK`:

```json
{
  "status": 200,
  "data": [
    {
      "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
      "division": {},
      "academic_year": {
        "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
        "year": 2569
      },
      "semester": 1,
      "title": "รายงานประจำเดือน",
      "due_date": "2026-11-30",
      "is_secret": false,
      "status": "pending",
      "created_by_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30004"
    }
  ],
  "message": "success"
}
```

`status` ใน endpoint นี้เป็น `pending` หรือ `overdue`

### `GET /topics/{topic_id}/my-submission`

ผู้ใช้ต้องอยู่ในรายชื่อผู้ต้องส่ง

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "topic": {},
    "submission": {
      "submission_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50001",
      "values": {},
      "files": [
        {
          "file_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50002",
          "field_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40004",
          "original_name": "evidence.pdf",
          "mime_type": "application/pdf",
          "size_bytes": 10240,
          "position": 1
        }
      ],
      "status": "submitted",
      "submitted_at": "2026-11-07T08:00:00Z",
      "updated_at": "2026-11-07T08:00:00Z"
    }
  },
  "message": "success"
}
```

ถ้ายังไม่เคยส่ง `submission` เป็น `null`

### `PUT /topics/{topic_id}/my-submission`

Request ใช้รูปแบบ `values` ตามตารางชนิด field ด้านบน:

```json
{
  "values": {
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb40003": "คำตอบ",
    "0199d6d0-bec9-7aa0-b2d8-96dc6fb40004": [
      "0199d6d0-bec9-7aa0-b2d8-96dc6fb50002"
    ]
  }
}
```

Response `200 OK` มีรูปแบบเดียวกับ `GET /topics/{topic_id}/my-submission`

- สร้างเมื่อยังไม่มี submission และแก้ของเดิมเมื่อมีแล้ว
- `submitted_at` เก็บเวลาส่งครั้งแรกและไม่เปลี่ยนเมื่อแก้
- ต้องเป็นผู้ต้องส่งและหัวข้อต้องเปิดอยู่
- field ที่ required ต้องมีค่าถูกชนิด
- validation ไม่ผ่านตอบ `400` ด้วย error envelope มาตรฐาน
- ไฟล์ staged ที่อ้างถึงจะเปลี่ยนเป็น attached; ไฟล์เดิมที่ถอดออกจะถูก trashed

กรณีผิดพลาด: ไม่พบหัวข้อ, หัวข้อปิด, ไม่มีสิทธิ์ หรือข้อมูลไม่ผ่าน validation

### `GET /topics/{topic_id}`

คืน Topic และหนึ่งแถวต่อผู้ต้องส่ง

Query:

| `status` | ความหมาย |
| --- | --- |
| ไม่ส่ง | ทุกสถานะ |
| `done` | `submitted` และ `late` |
| `pending` | `pending`, `overdue` และ `not_submitted` |

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "topic": {},
    "rows": [
      {
        "user": {
          "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
          "username": "teacher.one",
          "prefix": "นาง",
          "first_name": "สมหญิง",
          "last_name": "ใจดี",
          "full_name": "นางสมหญิง ใจดี",
          "avatar_url": "/api/users/0199d6d0-bec9-7aa0-b2d8-96dc6fb30007/avatar?v=4ef0c30beba82ce1"
        },
        "submission_id": null,
        "values": {
          "0199d6d0-bec9-7aa0-b2d8-96dc6fb40003": null
        },
        "files": [],
        "status": "pending",
        "submitted_at": null,
        "updated_at": null
      }
    ]
  },
  "message": "success"
}
```

หัวข้อทั่วไปเปิดให้ผู้ใช้ที่ login เห็นทุกแถว หัวข้อลับเปิดทุกแถวเฉพาะผู้บริหาร หัวหน้าฝ่าย และผู้สร้าง ผู้ต้องส่งทั่วไปเห็นเฉพาะแถวตนเอง ส่วนผู้ที่ไม่ถูกกำหนดจะได้ `rows: []`

### `GET /topics/{topic_id}/pending-names`

ใช้ได้เฉพาะผู้บริหารหรือผู้แก้หัวข้อ คืน array ของ user object แบบเดียวกับ `data.rows[].user` สำหรับผู้ต้องส่งที่ยังไม่มี submission รวมถึงหัวข้อลับ การดูรายชื่อด้วยบทบาทผู้บริหารไม่ได้ให้สิทธิ์แก้หัวข้อ

Response `200 OK`:

```json
{
  "status": 200,
  "data": [
    {
      "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
      "username": "teacher.one",
      "prefix": "นาง",
      "first_name": "สมหญิง",
      "last_name": "ใจดี",
      "full_name": "นางสมหญิง ใจดี"
    }
  ],
  "message": "success"
}
```

เมื่อทุกคนส่งแล้ว `data` เป็น `[]`

## 5. อัปโหลด เปิดดู และลบไฟล์

### `POST /uploads`

Content-Type: `multipart/form-data`

| Field | ชนิด | ความหมาย |
| --- | --- | --- |
| `topic_id` | UUID | หัวข้อปลายทาง |
| `field_id` | UUID | field ชนิด `file` |
| `file` | file | หนึ่งไฟล์ ขนาด 1 byte ถึง 50 MiB |

ตัวอย่าง:

```bash
curl -b cookies.txt \
  -F "topic_id=0199d6d0-bec9-7aa0-b2d8-96dc6fb40001" \
  -F "field_id=0199d6d0-bec9-7aa0-b2d8-96dc6fb40004" \
  -F "file=@evidence.pdf" \
  http://localhost:8081/api/uploads
```

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "file_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50002",
    "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
    "field_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40004",
    "original_name": "evidence.pdf",
    "mime_type": "application/pdf",
    "size_bytes": 10240,
    "status": "staged",
    "created_at": "2026-11-07T08:00:00Z"
  },
  "message": "success"
}
```

ไฟล์ staged ที่ไม่ได้จองอยู่ในร่างจะหมดอายุตามค่าตั้งต้น 24 ชั่วโมง ไฟล์ที่ถูกอ้างในร่างจะถูกเก็บไว้จนส่งจริง ล้างร่าง ถอดไฟล์จากร่าง หรือถอด assignment

กรณีผิดพลาด: ไฟล์ใหญ่เกิน/ว่าง, ไม่พบหัวข้อหรือ field, field ไม่ใช่ชนิดไฟล์, หัวข้อปิด หรือไม่มีสิทธิ์

### `DELETE /uploads/{file_id}`

ลบได้เฉพาะไฟล์ staged ของผู้ใช้เองที่ไม่ได้จองอยู่ในร่าง Response `200 OK` ใช้ success envelope แบบไม่มี `data`; ไฟล์ attached ต้องถอดผ่านการแก้ submission ส่วนไฟล์ที่อยู่ในร่างต้องถอดจากร่างก่อน ทั้งสองกรณีตอบ `409` ถ้าลบผ่าน endpoint นี้

```json
{
  "status": 200,
  "message": "success"
}
```

### `GET /files/{file_id}`

Query `download=true` บังคับ `Content-Disposition: attachment` ถ้าไม่ส่ง ระบบแสดง PDF, รูป raster และวิดีโอแบบ inline ส่วน SVG และชนิดอื่นดาวน์โหลดเป็นค่าเริ่มต้น

Response เป็น binary stream พร้อม header:

- `Content-Type`
- `Content-Disposition`
- `Cache-Control: private, no-store`
- `X-Content-Type-Options: nosniff`

ไฟล์ attached ใช้ scope เดียวกับตารางคำตอบ หัวข้อลับที่ไม่มีสิทธิ์ตอบ `403` ไฟล์ staged ที่ถูกจองไว้ในร่างเปิดได้เฉพาะเจ้าของซึ่งยังมี assignment ของหัวข้อนั้น UUID ที่ไม่มี เป็น staged ที่ไม่ได้จองในร่าง เป็นของผู้อื่น หรือเป็น trashed ตอบ `404`

## 6. หน้าแรกและสถิติ

### `GET /home`

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "my": {
      "near_due_count": 1,
      "counts": {
        "topic_count": 4,
        "required_count": 4,
        "submitted_count": 2,
        "pending_count": 1,
        "overdue_count": 1
      },
      "pending_topics": [],
      "recent_submissions": [],
      "divisions": [
        {
          "division": {},
          "counts": {}
        }
      ]
    },
    "overview": {
      "scope": "school",
      "total": {},
      "school": {},
      "divisions": []
    }
  },
  "message": "success"
}
```

- `pending_topics[]`: `uuid`, `title`, `division`, `academic_year`, `semester`, `due_date`, `is_secret`, `status`
- `recent_submissions[]`: `uuid`, `topic_id`, `title`, `division`, `academic_year`, `semester`, `due_date`, `status`, `submitted_at`, `updated_at`; สูงสุด 5 รายการ
- `overview` มีเฉพาะผู้บริหารและหัวหน้าฝ่าย ผู้ใช้อื่นได้ `null`
- `overview.scope` เป็น `school` สำหรับผู้บริหาร หรือ `division` สำหรับหัวหน้าฝ่าย; `total` รวมเฉพาะฝ่ายที่มีสิทธิ์ และ `divisions` ไม่มีฝ่ายอื่น
- `overview.school` คืนตัวเลขโรงเรียนเฉพาะผู้บริหาร สำหรับหัวหน้าฝ่ายเป็น `null` ให้ frontend อ่าน `overview.total` และชื่อฝ่ายแทน
- counts ทั้งหมดนับเฉพาะหัวข้อที่เปิดอยู่

### `GET /divisions/{code}/stats`

ผู้บริหารดูได้ทุกฝ่าย หัวหน้าฝ่ายดูได้เฉพาะฝ่ายตน

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "division": {},
    "stats": {
      "topic_count": 4,
      "required_count": 10,
      "submitted_count": 7,
      "pending_count": 2,
      "overdue_count": 1
    }
  },
  "message": "success"
}
```

กรณีผิดพลาด: ไม่มีสิทธิ์ตอบ `403`; ไม่พบฝ่ายตอบ `404`

## 7. แฟ้มของฉัน

### `GET /me/submissions`

Query:

| ชื่อ | Required | ความหมาย |
| --- | --- | --- |
| `year` | ไม่ | ปี พ.ศ. |
| `semester` | ไม่ | `1` หรือ `2`; ไม่ส่งคือทุกภาคเรียน |
| `division` | ไม่ | รหัสฝ่าย เช่น `aca`; ไม่ส่งคือทุกฝ่าย |
| `q` | ไม่ | ค้นบางส่วนในชื่อหัวข้อ, JSON คำตอบ และชื่อไฟล์ |

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "years": [
      {
        "academic_year": 2569,
        "submissions": [
          {
            "submission_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50001",
            "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
            "topic_title": "รายงานประจำเดือน",
            "division": {},
            "semester": 1,
            "due_date": "2026-11-30",
            "is_open": true,
            "is_secret": false,
            "values": {},
            "status": "submitted",
            "submitted_at": "2026-11-07T08:00:00Z",
            "updated_at": "2026-11-07T08:00:00Z",
            "files": [
              {
                "file_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50002",
                "field_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40004",
                "original_name": "evidence.pdf",
                "mime_type": "application/pdf",
                "size_bytes": 10240,
                "position": 1,
                "created_at": "2026-11-07T08:00:00Z"
              }
            ]
          }
        ]
      }
    ]
  },
  "message": "success"
}
```

รวมประวัติจากหัวข้อที่ปิดแล้วและเรียงปีล่าสุดก่อน

### `GET /me/files.zip`

รองรับ query `year` เป็นปี พ.ศ., `semester=1|2` และ `division=aca|bud|per|gen` ทุกตัวไม่บังคับและใช้ร่วมกันได้ หากไม่ส่งจะรวมทุกปี ทุกภาคเรียน และทุกฝ่ายของผู้ใช้ปัจจุบัน รหัสฝ่ายที่ไม่พบได้ ZIP ว่าง

Response `200 OK` เป็น `application/zip` แบบ stream พร้อม `Content-Disposition: attachment` ภายในจัดไฟล์ใต้โฟลเดอร์ `ปี/ฝ่าย/หัวข้อ/`

## 8. ค้นหา

### `GET /search`

Query:

| ชื่อ | ค่าเริ่มต้น | กฎ |
| --- | --- | --- |
| `q` | ว่าง | ไม่เกิน 200 ตัวอักษร |
| `division` | ทุกฝ่าย | รหัสฝ่าย ไม่เกิน 8 ตัวอักษร |
| `year` | ทุกปี | ปี พ.ศ. 2400-3000 |
| `semester` | ทุกภาค | `1` หรือ `2` |
| `by` | ทุกคน | UUID ของผู้ส่งจาก `/users` |
| `page` | `1` | 1-1,000,000 |
| `page_size` | `20` | 1-100 |

`q` ค้นในชื่อหัวข้อ ฝ่าย ผู้ส่ง ค่า JSON และชื่อไฟล์แบบไม่แยกตัวพิมพ์ รองรับภาษาไทย

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "items": [
      {
        "submission_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb50001",
        "topic": {
          "topic_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40001",
          "title": "รายงานประจำเดือน",
          "division": {},
          "academic_year": 2569,
          "semester": 1,
          "due_date": "2026-11-30",
          "is_open": true,
          "is_secret": false
        },
        "submitted_by": {
          "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
          "username": "teacher.one",
          "prefix": "นาง",
          "first_name": "สมหญิง",
          "last_name": "ใจดี",
          "full_name": "นางสมหญิง ใจดี",
          "avatar_url": "/api/users/0199d6d0-bec9-7aa0-b2d8-96dc6fb30007/avatar?v=4ef0c30beba82ce1"
        },
        "values": {},
        "files": [],
        "status": "submitted",
        "submitted_at": "2026-11-07T08:00:00Z",
        "updated_at": "2026-11-07T08:00:00Z"
      }
    ],
    "topics": [],
    "topic_total": 0,
    "pagination": {
      "page": 1,
      "page_size": 20,
      "total": 1,
      "total_pages": 1
    }
  },
  "message": "success"
}
```

`topics` คืนหัวข้อที่ชื่อตรง `q` สูงสุด 20 รายการและใช้ schema เดียวกับ `items[].topic`; ถ้าไม่ส่ง `q` จะเป็น `[]` การนับและ pagination เกิดหลังตรวจ scope จึงไม่เปิดเผยจำนวนข้อมูลลับ ผู้ใช้ทั่วไปเห็นคำตอบลับเฉพาะของตน

## 9. จัดการผู้ใช้สำหรับแอดมิน

### `GET /admin/users`

Response `200 OK`: `data` เป็น array ของผู้ใช้:

```json
{
  "status": 200,
  "data": [
    {
      "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
      "username": "teacher.one",
      "prefix": "นาง",
      "first_name": "สมหญิง",
      "last_name": "ใจดี",
      "full_name": "นางสมหญิง ใจดี",
      "avatar_url": "/api/users/0199d6d0-bec9-7aa0-b2d8-96dc6fb30007/avatar?v=4ef0c30beba82ce1",
      "is_exec": false,
      "is_admin": false,
      "is_active": true,
      "divisions": [],
      "deactivated_at": null,
      "created_at": "2026-11-07T08:00:00Z",
      "updated_at": "2026-11-07T08:00:00Z"
    }
  ],
  "message": "success"
}
```

### `POST /admin/users`

Request:

```json
{
  "username": "teacher.one",
  "password": "safe-password",
  "prefix": "นาง",
  "first_name": "สมหญิง",
  "last_name": "ใจดี",
  "is_exec": false,
  "is_admin": false
}
```

- username ยาว 3-32 ตัว ใช้ตัวพิมพ์เล็ก ตัวเลข `.`, `_`, `-`
- password อย่างน้อย 8 ตัวอักษรและไม่เกิน 72 bytes
- `prefix` ไม่เกิน 30 ตัวอักษร, `first_name` บังคับและไม่เกิน 120, `last_name` ไม่เกิน 120
- ยังรับ `full_name` เพื่อรองรับ client เก่า แต่ห้ามส่งพร้อม `prefix`, `first_name` หรือ `last_name`

Response `200 OK`: `data` เป็น admin user object

```json
{
  "status": 200,
  "data": {
    "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
    "username": "teacher.one",
    "prefix": "นาง",
    "first_name": "สมหญิง",
    "last_name": "ใจดี",
    "full_name": "นางสมหญิง ใจดี",
    "avatar_url": null,
    "is_exec": false,
    "is_admin": false,
    "is_active": true,
    "divisions": [],
    "deactivated_at": null,
    "created_at": "2026-11-07T08:00:00Z",
    "updated_at": "2026-11-07T08:00:00Z"
  },
  "message": "success"
}
```

กรณีผิดพลาด: ข้อมูลไม่ผ่าน validation หรือ username ซ้ำ (`409`)

### `PATCH /admin/users/{user_id}`

ส่งอย่างน้อยหนึ่ง property:

```json
{
  "username": "teacher.updated",
  "prefix": "นาง",
  "first_name": "สมหญิง",
  "last_name": "ใจดี",
  "is_exec": false,
  "is_admin": false,
  "is_active": true
}
```

Response `200 OK` ใช้ envelope เดียวกับการสร้างผู้ใช้ โดย `data` เป็น admin user object ล่าสุด ใช้ `is_active: false` เพื่อปิดบัญชีโดยไม่ลบประวัติ

หากปิดบัญชีหรือถอน `is_admin` ของแอดมินที่เปิดใช้งานคนสุดท้ายจะได้ `409` การแก้ไขที่สำเร็จบันทึกในประวัติการทำรายการด้วย

### `POST /admin/users/{user_id}/password`

Request:

```json
{
  "password": "new-safe-password"
}
```

Response `200 OK`:

```json
{
  "status": 200,
  "message": "success"
}
```

การตั้งรหัสผ่านใหม่ยกเลิก session เดิมทั้งหมดของผู้ใช้นั้น

### `POST /admin/users/import`

Content-Type: `multipart/form-data` ใช้ field ชื่อ `file` รองรับ `.csv` และ `.xlsx` ขนาดไม่เกิน 3 MiB และไม่เกิน 2,000 แถว

หัวตาราง:

| คำนำหน้า | ชื่อ | นามสกุล | username | รหัสผ่านเริ่มต้น |
| --- | --- | --- | --- | --- |

ผู้ใช้ที่นำเข้าเป็นบุคลากรทั่วไป ไม่เป็นผู้บริหารหรือแอดมิน และอยู่ทุกฝ่ายอัตโนมัติ

Response `200 OK`:

```json
{
  "status": 200,
  "data": {
    "imported": 25
  },
  "message": "success"
}
```

หากมีข้อมูลผิดจะไม่บันทึกทั้งไฟล์:

```json
{
  "status": 400,
  "message": "Import file contains invalid rows"
}
```

กรณีผิดพลาดอื่น: ไม่ได้ส่งไฟล์, ไฟล์ใหญ่เกิน, อ่านไฟล์ไม่ได้ หรือชนิดไฟล์ไม่รองรับ

### `GET /admin/users/import/template.csv`

Response `200 OK` เป็น binary attachment ชนิด `text/csv` ชื่อ `sdms-users-template.csv`

### `GET /admin/users/import/template.xlsx`

Response `200 OK` เป็น binary XLSX attachment ชื่อ `sdms-users-template.xlsx`

## 10. ฝ่ายและปีการศึกษาสำหรับแอดมิน

### `GET /admin/divisions`

Response `200 OK`:

```json
{
  "status": 200,
  "data": [
    {
      "division_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30001",
      "code": "aca",
      "name": "ฝ่ายวิชาการ",
      "short_name": "วิชาการ",
      "sort_order": 1,
      "head_user": {
        "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007",
        "username": "teacher.one",
        "prefix": "นาง",
        "first_name": "สมหญิง",
        "last_name": "ใจดี",
        "full_name": "นางสมหญิง ใจดี"
      }
    }
  ],
  "message": "success"
}
```

ฝ่ายที่ยังไม่มีหัวหน้าจะได้ `head_user: null`

### `PUT /admin/divisions/{code}/head`

Request:

```json
{
  "user_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb30007"
}
```

ผู้ใช้ต้องเปิดใช้งาน ไม่ใช่ผู้บริหาร และยังไม่เป็นหัวหน้าฝ่ายอื่น Response `200 OK` ใช้ success envelope โดย `data` เป็น admin division object ล่าสุด

กรณีผิดพลาด: ไม่พบฝ่าย/ผู้ใช้, ผู้ใช้เป็นผู้บริหาร, บัญชีถูกปิด หรือเป็นหัวหน้าฝ่ายอื่นอยู่แล้ว

### `GET /admin/years`

Response `200 OK` เรียงปีล่าสุดก่อน:

```json
{
  "status": 200,
  "data": [
    {
      "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40002",
      "year": 2569,
      "is_current": true,
      "current_semester": 1,
      "topic_count": 10,
      "created_at": "2026-05-01T00:00:00Z"
    }
  ],
  "message": "success"
}
```

### `POST /admin/years`

Request:

```json
{
  "year": 2570,
  "current_semester": 1
}
```

`year` ต้องอยู่ระหว่าง 2400-3000 และ semester เป็น 1 หรือ 2 หากไม่ส่ง semester ใช้ 1 ปีใหม่จะยังไม่เป็นปีปัจจุบัน

Response `200 OK`: `data` เป็น academic year object แบบเดียวกับรายการใน `/admin/years`

```json
{
  "status": 200,
  "data": {
    "academic_year_id": "0199d6d0-bec9-7aa0-b2d8-96dc6fb40005",
    "year": 2570,
    "is_current": false,
    "current_semester": 1,
    "topic_count": 0,
    "created_at": "2026-11-08T08:00:00Z"
  },
  "message": "success"
}
```

กรณีผิดพลาด: ข้อมูลไม่ผ่าน validation หรือปีการศึกษาซ้ำ (`409`)

### `POST /admin/years/{year}/current`

Body ไม่บังคับ:

```json
{
  "current_semester": 2
}
```

ถ้าไม่ส่ง body จะใช้ semester เดิมของปีนั้น ตั้งสำเร็จแล้วปีอื่นจะถูกเปลี่ยนเป็น `is_current: false`

Response `200 OK` ใช้ success envelope โดย `data` เป็น academic year object ล่าสุดที่มี `is_current: true`

กรณีผิดพลาด: ปีหรือภาคเรียนไม่ถูกต้อง หรือไม่พบปีการศึกษา

## 11. ภาพรวมและประวัติสำหรับแอดมิน

ทั้งสอง endpoint ต้อง login ด้วยบัญชี `is_admin = true`; ผู้บริหารที่ไม่มีบทบาทแอดมินจะได้ `403`

### `GET /admin/overview`

คืนจำนวนผู้ใช้และหัวข้อทุกปี รวมทั้งขนาดไฟล์ที่ระบบยังติดตามอยู่ โดยไม่คืนเนื้อหาหรือคำตอบลับ

```json
{
  "status": 200,
  "data": {
    "users": {
      "total": 42,
      "active": 40,
      "inactive": 2,
      "active_admins": 2
    },
    "topics": {
      "total": 20,
      "open": 8,
      "closed": 12
    },
    "storage": {
      "files": 100,
      "bytes": 104857600
    }
  },
  "message": "success"
}
```

`storage` นับไฟล์สถานะ `staged` และ `attached` โดยไม่นับ `trashed` ขนาดนี้มาจาก metadata ของไฟล์ในฐานข้อมูล ไม่ใช่ยอดใช้งานหรือค่าบริการจริงจากผู้ให้บริการ storage

### `GET /admin/audit-logs`

| Query | ความหมาย |
| --- | --- |
| `limit` | จำนวนรายการ 1–100 ค่าเริ่มต้น 50 |
| `before` | UUID จาก `next_cursor` ของหน้าก่อน |
| `actor_id` | กรองตามบัญชีผู้ทำรายการ |
| `target_id` | กรองตามบัญชี ฝ่าย ปีการศึกษา หรือหัวข้อที่ถูกแก้ไข |
| `action` | กรองตามชนิดรายการ เช่น `user.updated` |

คืน `data.items` เรียง UUIDv7 ล่าสุดก่อน และ `data.next_cursor` เป็น UUID สำหรับหน้าถัดไป หรือ `null` เมื่อจบรายการ ตัวกรองทั้งหมดใช้ร่วมกันได้ UUID ผิดรูปแบบหรือ `limit` นอกช่วงจะได้ `400`

แต่ละรายการประกอบด้วย `uuid`, `actor_id`, `actor_name`, `action`, `resource`, `target_id`, `metadata`, `created_at` ชื่อผู้ทำรายการเป็นชื่อ ณ เวลาทำรายการ งาน CLI/ระบบใช้ `actor_id: null` และ `actor_name: "system"` การนำเข้าเป็นชุดใช้ `target_id: null`

| Action | รายการที่บันทึก |
| --- | --- |
| `user.created` | เพิ่มบัญชี รวมคำสั่งสร้างแอดมิน |
| `user.updated` | แก้ข้อมูล สิทธิ์ หรือสถานะบัญชี พร้อมสิทธิ์ก่อนแก้ |
| `user.password_reset` | ตั้งรหัสผ่านใหม่ โดยไม่บันทึกรหัสผ่านหรือ hash |
| `user.profile_updated` | ผู้ใช้แก้ชื่อหรือรูปโปรไฟล์ของตน เก็บเฉพาะชื่อ fields ที่แก้ เช่น `avatar` |
| `user.password_changed` | ผู้ใช้ยืนยันรหัสเดิมแล้วเปลี่ยนรหัสผ่านเอง พร้อมยกเลิกทุก session |
| `users.imported` | นำเข้าบุคลากรสำเร็จ พร้อมจำนวนและ `user_ids` ของบัญชีที่สร้าง |
| `division.head_changed` | เปลี่ยนหัวหน้าฝ่าย พร้อม UUID คนเดิมและคนใหม่ |
| `academic_year.created` | เพิ่มปีการศึกษา |
| `academic_year.current_changed` | เปลี่ยนปีหรือภาคเรียนปัจจุบัน |
| `topic.created`, `topic.updated`, `topic.closed`, `topic.reopened`, `topic.deleted` | เปลี่ยนแปลงหัวข้อ โดยไม่คัดลอกชื่อหัวข้อ ช่องฟอร์ม หรือคำตอบลับลงในประวัติ |

บันทึกเฉพาะรายการที่สำเร็จใน transaction เดียวกับการเปลี่ยนแปลง หากเขียนประวัติไม่ได้ ระบบจะยกเลิกการเปลี่ยนแปลงด้วย ประวัติหัวข้อยังอยู่หลังลบหัวข้อ ไม่มี API แก้หรือลบประวัติ และไม่มีการสร้างประวัติย้อนหลังสำหรับข้อมูลเดิม

### ป้องกันแอดมินคนสุดท้าย

`PATCH /admin/users/{user_id}` จะได้ `409` พร้อมข้อความ `Cannot deactivate or remove the role of the last active administrator` หากปิดบัญชีหรือถอน `is_admin` ของแอดมินที่เปิดใช้งานคนสุดท้าย แม้มีคำขอพร้อมกันหลายรายการ บัญชีแอดมินที่ปิดใช้งานแล้วไม่นับเป็นผู้ดูแลที่เหลืออยู่

### เริ่มใช้งานหลังอัปเดต

รัน `go run ./cmd/migrate` เพื่อเพิ่มตาราง `audit_logs` และ indexes ก่อนเปิด API รุ่นใหม่ หากใช้ database role แยกสำหรับ runtime ให้ role นั้นมีสิทธิ์ `SELECT, INSERT` บนตาราง `audit_logs` ด้วย โดยใช้ช่องทาง migration เดิมของระบบ

## 12. รายงานสำหรับผู้บริหาร

ต้อง login และมี `is_exec = true` บัญชีที่มีทั้ง `is_exec` และ `is_admin` ใช้ได้ แอดมิน หัวหน้าฝ่าย หรือบุคลากรที่ไม่มี `is_exec` จะได้ `403`

### `GET /executive/reports`

ตัวอย่าง: `GET /api/executive/reports?year=2569&semester=2`

| Query | ค่า | ค่าเริ่มต้น |
| --- | --- | --- |
| `year` | ปีการศึกษา พ.ศ. 2400–3000 ที่มีในระบบ | ปีการศึกษาปัจจุบันที่ตั้งไว้ |
| `semester` | `1` หรือ `2` | รวมทั้งสองภาคเรียน |

รายงานรวมทั้งหัวข้อที่เปิดและปิดรับแล้ว ใช้รายชื่อผู้ต้องส่งใน `topic_assignees` และเก็บการนับบัญชีที่ปิดใช้งานแต่ยังอยู่ในรายชื่อนั้น ตัวเลขทั้งหมดเป็นข้อมูลที่ยังเก็บอยู่ ณ เวลาสร้างรายงาน ไม่ใช่การจำลองสถานะฐานข้อมูลกลับไปในวันสิ้นภาคเรียน

`data` ประกอบด้วย:

| Field | ความหมาย |
| --- | --- |
| `period` | `year`, `semester`; ภาคเรียน `null` หมายถึงทั้งปี |
| `previous_period` | ปีก่อนเมื่อดูทั้งปี หรือภาคเรียนก่อนเมื่อเลือกภาคเรียน เช่น ภาคเรียน 1 เทียบภาคเรียน 2 ของปีก่อน |
| `generated_at` | เวลาสร้างรายงานแบบ RFC 3339 |
| `school` | `current`, `previous`, `submission_rate_change` ของทั้งโรงเรียน |
| `divisions[]` | `division` พร้อม `current`, `previous`, `submission_rate_change` เรียงตามลำดับฝ่าย |
| `trend[]` | 4 ภาคเรียนต่อเนื่อง เรียงเก่าไปใหม่ แต่ละรายการมี `year`, `semester`, `school`, `divisions[]` ซึ่งแต่ละฝ่ายมี `division`, `metrics` |

แนวโน้มสิ้นสุดที่ภาคเรียนที่เลือก หรือภาคเรียน 2 ของปีที่เลือกเมื่อดูทั้งปี ช่วงที่ไม่มีข้อมูลคืนจำนวนเป็น 0 และอัตราเป็น `null`

แต่ละชุด `metrics` มี:

| Field | ความหมาย |
| --- | --- |
| `topic_count` | จำนวนหัวข้อ รวมถึงหัวข้อที่ไม่มีผู้ต้องส่ง |
| `required_count` | จำนวนรายการที่ต้องส่ง รวมทุกหัวข้อ บุคคลเดียวมีหลายรายการได้ |
| `submitted_count` | จำนวนที่ส่งแล้ว ทั้งตรงเวลาและล่าช้า |
| `on_time_count` | จำนวนส่งตรงเวลา โดยนับวันครบกำหนดจนถึงก่อนเที่ยงคืนเวลาไทย |
| `late_count` | จำนวนส่งหลังวันครบกำหนด |
| `pending_count` | จำนวนที่ยังไม่ส่งและยังไม่พ้นกำหนด ณ วันสร้างรายงาน |
| `overdue_count` | จำนวนที่ยังไม่ส่งและพ้นวันครบกำหนดแล้ว |
| `submission_rate` | `submitted_count / required_count × 100` |
| `on_time_rate` | `on_time_count / required_count × 100` |

อัตราเป็นร้อยละ 0–100 ปัดทศนิยมสองตำแหน่ง และเป็น `null` เมื่อ `required_count = 0` อัตราทั้งโรงเรียนคำนวณจากจำนวนรวม ไม่ใช่เฉลี่ยร้อยละของแต่ละฝ่าย `submission_rate_change` คืออัตราปัจจุบันลบอัตราช่วงก่อน หน่วยจุดร้อยละ เช่น 50% → 70% เท่ากับ `20` หากช่วงใดไม่มีฐานคำนวณจะเป็น `null`

### `GET /executive/reports/export`

ใช้ `year` และ `semester` เช่นเดียวกับรายงาน JSON และต้องส่ง `format=xlsx` หรือ `format=pdf`

- Excel: ไฟล์ `.xlsx` มีแผ่นงาน **สรุป**, **เปรียบเทียบฝ่าย**, **แนวโน้ม** พร้อมตัวเลขและอัตราเป็นชนิดตัวเลขจริง
- PDF: รายงาน A4 แนวนอนภาษาไทย มีตารางเปรียบเทียบและกราฟแท่งแนวโน้ม พร้อมวันที่สร้างรายงานและการแบ่งหน้า
- ส่งเป็น binary attachment ชื่อ `sdms-report-{year}-semester-{1|2|all}.{xlsx|pdf}` ไม่ครอบ JSON envelope
- รายงาน JSON และไฟล์ส่งออกใช้ `Cache-Control: private, no-store`

กรณีผิดพลาด: query หรือรูปแบบไฟล์ผิดได้ `400`; ยังไม่ login ได้ `401`; ไม่มีบทบาทผู้บริหารได้ `403`; ปีที่ระบุไม่มีได้ `404`; ไม่ระบุปีและระบบยังไม่ตั้งปีปัจจุบันได้ `409`

รายงานนี้ไม่เพิ่มขั้นตอนอนุมัติ/ส่งกลับแก้ไข และไม่เพิ่มสิทธิ์จัดการผู้ใช้หรือหัวข้อให้ผู้บริหาร ใช้งานกับ schema เดิมได้โดยไม่ต้องเพิ่มตารางสำหรับฟีเจอร์รายงาน

## HTTP status เฉพาะโดเมน

error response จะไม่มี field `code` หรือ `details`; client ใช้ HTTP status ร่วมกับ `message`

| HTTP | กรณี |
| --- | --- |
| `400` | UUID/ปี/ฝ่าย/query ไม่ถูกต้อง, รหัสเดิมไม่ถูกต้อง, profile มี property ที่ไม่รองรับ, ค่าร่าง/คำตอบไม่ผ่าน validation, field ไม่ใช่ชนิดไฟล์ หรือ import ไม่ใช่ CSV/XLSX |
| `404` | ไม่พบผู้ใช้ ฝ่าย ปีการศึกษา หัวข้อ field หรือไฟล์ |
| `409` | username/ปีซ้ำ, ยังไม่มีปีปัจจุบัน, ไม่มีผู้ต้องส่ง, พยายามถอดผู้ที่ส่งแล้ว, เปลี่ยนชนิด field หลังมีคำตอบ, ลบหัวข้อที่มีคำตอบ, ส่ง/บันทึกร่างหลังปิดหัวข้อ, revision ร่างไม่ตรง, ถอนแอดมินที่เปิดใช้งานคนสุดท้าย หรือลบไฟล์ที่ attached/จองในร่างโดยตรง |

## 13. เครื่องมือสำหรับหัวหน้าฝ่าย

ทุก endpoint ในส่วนนี้ต้อง login และเป็นหัวหน้าฝ่ายที่ตรงกับ `{code}` หรือมี `is_exec = true` สิทธิ์แอดมินเพียงอย่างเดียวไม่เพียงพอ บัญชีที่เป็นทั้งแอดมินและหัวหน้าฝ่ายใช้ได้เฉพาะฝ่ายที่รับผิดชอบ ตรวจบทบาทจากฐานข้อมูลใหม่ทุก request จึงหมดสิทธิ์ทันทีเมื่อเปลี่ยนหัวหน้าฝ่าย ใช้ session cookie เดิมได้ และ response ทุกชนิดมี `Cache-Control: private, no-store`

### `GET /divisions/{code}/reports`

ตัวอย่าง `GET /api/divisions/aca/reports?year=2569&semester=2`

ใช้ query `year` และ `semester` รวมถึงสูตรคำนวณเดียวกับรายงานผู้บริหาร: ไม่ส่งปีใช้ปีปัจจุบัน ไม่ส่งภาคเรียนรวมทั้งปี รวมงานเปิดและปิดรับ เปรียบเทียบปีหรือภาคเรียนก่อน และแนวโน้ม 4 ภาคเรียน นับจากรายชื่อผู้ต้องส่งจริงรวมบัญชีที่ปิดใช้งาน ใช้ข้อมูลปัจจุบันของหัวข้อในปีนั้น ไม่ใช่การย้อนคืน snapshot ณ วันในอดีต

`data` ประกอบด้วย `division`, `period`, `previous_period`, `generated_at`, `current`, `previous`, `submission_rate_change`, `trend[]` โดย `current` และ `previous` ใช้ชุด ExecutiveMetrics ในหัวข้อ 12 ส่วนแต่ละ trend มี `year`, `semester`, `metrics` ทั้งหมดเป็นเฉพาะฝ่ายที่ระบุ ไม่มี `school` หรือรายการฝ่ายอื่น ช่วงที่ไม่มีผู้ต้องส่งมีอัตรา `null`

### `GET /divisions/{code}/reports/export`

ตัวอย่าง `GET /api/divisions/aca/reports/export?year=2569&semester=2&format=pdf`

รองรับ `format=xlsx|pdf` ใช้ scope และช่วงเวลาเดียวกับ JSON รายงาน ไฟล์มีสรุป เปรียบเทียบช่วงก่อน และแนวโน้มเฉพาะฝ่ายนั้น Excel เก็บตัวเลขจริง ส่วน PDF รองรับภาษาไทย ส่งกลับ binary attachment จึงต้องอ่านเป็นไฟล์

### `GET /divisions/{code}/dashboard`

ตัวอย่าง `GET /api/divisions/aca/dashboard?year=2569&semester=2&status=near_due&near_due_days=7&limit=20`

| Query | ค่าเริ่มต้น / ความหมาย |
|---|---|
| `year` | ปีปัจจุบัน ช่วง 2400–3000 |
| `semester` | ไม่ส่งคือทั้งปี; รองรับ 1 หรือ 2 |
| `near_due_days` | 7; ช่วง 1–30 วัน |
| `status` | `all`; เลือก `near_due`, `overdue`, `pending` |
| `limit` | 20; ช่วง 1–100 |
| `before` | UUID จาก `next_cursor` หน้าก่อน |

`data` มี `division`, `period`, `generated_at`, `near_due_days`, `counts`, `topics[]`, `next_cursor` นับเฉพาะหัวข้อเปิดในฝ่ายและช่วงเวลาที่เลือก

- `counts.open_topic_count`: จำนวนหัวข้อเปิด รวมที่ไม่มีผู้ต้องส่งหรือส่งครบแล้ว
- `counts.required_count`, `submitted_count`: จำนวนงานที่ต้องส่งและส่งแล้ว
- `counts.pending_count`: ยังไม่ส่งและกำหนดส่งตั้งแต่วันนี้เป็นต้นไป
- `counts.near_due_count`: ส่วนหนึ่งของ pending ที่กำหนดส่งตั้งแต่วันนี้ถึงวันนี้บวก `near_due_days` รวมวันปลายทาง
- `counts.overdue_count`: ยังไม่ส่งและเลยวันกำหนดแล้ว

เทียบวันตาม Asia/Bangkok; `pending_count + overdue_count = required_count - submitted_count` ตัวเลข summary ไม่เปลี่ยนตาม `status`, `limit` หรือ `before`

`topics[]` มีเฉพาะหัวข้อที่ยังมีผู้ไม่ส่ง เรียง UUID จากใหม่ไปเก่า แต่ละรายการมี `uuid`, `title`, `due_date` (YYYY-MM-DD), `is_secret`, `required_count`, `submitted_count`, `outstanding_count`, `status` โดย `status=near_due` รวมวันนี้ถึงขอบเขต, `overdue` คือก่อนวันนี้, `pending` คือหลังขอบเขตใกล้ครบกำหนด กรอง `status=all` เพื่อดูทั้งหมด รวมชื่อหัวข้อลับของฝ่ายตนได้ ไม่มีรายชื่อบุคคลใน response นี้ ให้เจาะรายชื่อด้วย `GET /topics/{topic_id}/pending-names` ค่า `next_cursor=null` หมายถึงหน้าสุดท้าย

### `GET /divisions/{code}/audit-logs`

รองรับ `limit` (default 20, 1–100), `before` (UUID), `topic_id` (UUID), `action` (`topic.created`, `topic.updated`, `topic.closed`, `topic.reopened`, `topic.deleted`)

`data` มี `items[]` และ `next_cursor` โดยแต่ละ item ใช้ AuditLog รูปแบบเดียวกับหัวข้อ 11 แต่จำกัดเฉพาะ resource `topic` ของฝ่ายนั้น ไม่มีประวัติผู้ใช้ รหัสผ่าน การตั้งหัวหน้าฝ่าย หรือปีการศึกษา การส่ง UUID หัวข้อต่างฝ่ายไม่เปิดเผยข้อมูล

event มีผู้กระทำและเวลา; `topic.updated` ระบุชื่อ properties ใน `metadata.changed_fields` โดยไม่เก็บชื่อหัวข้อ ข้อความคำตอบ หรือป้ายช่องฟอร์ม `metadata.division_id` ที่บันทึกใหม่ทำให้ยังอ่านประวัติได้หลังลบหัวข้อ ประวัติเก่าที่ไม่มีรหัสฝ่ายจะแสดงเฉพาะเมื่อหัวข้อยังอยู่และยืนยันฝ่ายได้

ข้อผิดพลาด: ไม่ login `401`, ไม่มีสิทธิ์ฝ่าย `403`, ไม่พบฝ่าย/ปี `404`, ไม่มีปีปัจจุบัน `409`, query ไม่ถูกต้อง `400` ฟีเจอร์นี้ใช้ schema เดิมรวมตาราง `audit_logs` โดยไม่ต้องเพิ่ม migration

## 14. เครื่องมือส่วนตัวสำหรับคุณครู

ใช้ session cookie เพื่อกำหนดเจ้าของข้อมูลทุกครั้ง ไม่รับ UUID ผู้ใช้เป้าหมายจาก client ความสามารถด้านบัญชีใช้ได้กับผู้ที่ login ทุกบทบาท แต่ไม่ได้ให้สิทธิ์เปลี่ยน role, username หรือสถานะบัญชี

### `PATCH /me`

```json
{
  "prefix": "นาง",
  "first_name": "สมหญิง",
  "last_name": "ใจดี"
}
```

ส่งอย่างน้อยหนึ่ง field; จำกัดคำนำหน้า 30 ตัวอักษร ชื่อ/นามสกุล 120 ตัวอักษร ตัดช่องว่างหัวท้าย ชื่อห้ามว่าง ส่วนคำนำหน้าและนามสกุลล้างด้วย `""` ได้ Property อื่น เช่น `is_admin`, `is_exec`, `username`, `user_id` ถูกปฏิเสธด้วย `400` ขนาด body ไม่เกิน 4096 bytes

ตอบ `200` โดย `data` เป็น profile รูปแบบเดียวกับ `GET /me` บันทึก audit เฉพาะชื่อ fields ที่เปลี่ยน ไม่เก็บค่าชื่อใหม่

### รูปโปรไฟล์ `/me/avatar`

ใช้ session cookie ของเจ้าของบัญชีทุกครั้ง หากยังไม่มีรูป `GET /me` จะส่ง `data.avatar_url` เป็น `null` ให้หน้าเว็บแสดงรูปเริ่มต้น

- `PUT /me/avatar` รับ `multipart/form-data` ช่อง `file` เพียงไฟล์เดียว รองรับ JPEG, PNG และ WebP ขนาดไม่เกิน 5 MiB และไม่เกิน 4096 พิกเซลต่อด้าน ระบบตรวจข้อมูลภาพจริง แปลงเป็น PNG และย่อให้ด้านยาวไม่เกิน 512 พิกเซลโดยรักษาสัดส่วน
- `GET /me/avatar` ส่งไฟล์ `image/png` แบบ inline พร้อม `Cache-Control: private, no-store` ถ้ายังไม่มีรูปจะตอบ `404`
- `DELETE /me/avatar` ลบรูปของตนโดยไม่ต้องส่ง body

ทั้ง `PUT` และ `DELETE` ตอบ `200` พร้อม profile แบบเดียวกับ `GET /me` ใช้ `data.avatar_url` เช่น `/api/me/avatar?v=4ef0c30beba82ce1` เป็น `src` ของรูปบน origin ของ API ได้เลย ค่า `v` เปลี่ยนเมื่อเปลี่ยนรูป ผู้ใช้ที่เปิด URL จะเห็นเฉพาะรูปของบัญชีที่ล็อกอินอยู่ หลังลบรูปค่า URL จะเป็น `null`

หากไฟล์เสีย ชนิดไม่รองรับ มิติภาพเกินกำหนด หรือส่งช่องอื่นมาด้วย ระบบตอบ `400` หากขนาดไฟล์เกินกำหนดจะตอบ `413` และหากไม่มี session จะตอบ `401`

```bash
curl -b cookies.txt -X PUT -F "file=@avatar.jpg" http://localhost:8081/api/me/avatar
```

### `POST /me/password`

```json
{
  "current_password": "old-password",
  "new_password": "new-password"
}
```

รหัสใหม่ต้องต่างจากรหัสเดิม ไม่เป็นช่องว่างล้วน และมีความยาว 8–72 UTF-8 bytes รหัสเดิมผิดตอบ `400` โดยไม่ออกจากระบบ เมื่อสำเร็จตอบ `200` แบบไม่มี data ลบทุก session รวมอุปกรณ์ปัจจุบัน และล้าง cookie ให้ frontend ไปหน้า login การเปลี่ยน hash การลบ session และ audit อยู่ใน transaction เดียวกัน ไม่บันทึกรหัสผ่านลง audit

### ร่างส่วนตัว `GET/PUT/DELETE /topics/{topic_id}/my-draft`

อ่านร่างด้วย GET:

```json
{
  "status": 200,
  "data": {
    "draft": {
      "draft_id": "01900000-0000-7000-8000-000000000001",
      "values": {},
      "revision": 1,
      "updated_at": "2026-12-10T06:00:00Z"
    }
  },
  "message": "success"
}
```

ถ้าไม่มีร่าง `data.draft` เป็น `null` ส่งร่างด้วย PUT:

```json
{
  "revision": 0,
  "values": {
    "<field_id>": "คำตอบบางส่วน"
  }
}
```

- ใช้ `revision: 0` ตอนสร้างครั้งแรก ต่อไปส่ง revision ล่าสุดจาก GET/PUT; เมื่อบันทึกสำเร็จเลขจะเพิ่ม 1 ถ้าไม่ตรงตอบ `409` ให้โหลดและตรวจร่างล่าสุดก่อนบันทึกใหม่
- PUT แทนที่ values ของร่างทั้งชุด บันทึก field ที่ required ไม่ครบได้ แต่ค่าที่กรอกต้องถูกชนิดและอยู่ในแบบฟอร์มปัจจุบัน ขนาด request ไม่เกิน 1 MiB
- แนบไฟล์ด้วย upload UUID รูปแบบเดียวกับ submission ไฟล์ต้องเป็นของตนและตรงหัวข้อ/ช่อง ไฟล์ staged ที่อยู่ในร่างจะไม่ถูกล้างด้วย TTL และเจ้าของเปิดผ่าน `/files/{file_id}` ได้ ผู้อื่นรวมผู้จัดการหัวข้อเปิดไฟล์ร่างไม่ได้
- การลบไฟล์ผ่าน `/uploads/{file_id}` ขณะอยู่ในร่างตอบ `409` ต้องเอา UUID ออกจากร่างหรือทิ้งร่างก่อน
- ร่างแยกตารางจากคำตอบจริง จึงไม่แสดงในตารางคำตอบของผู้อื่น การค้นหาคำตอบ แฟ้มสะสมงาน หรือยอดส่งงาน
- ส่งจริงด้วย `PUT /topics/{topic_id}/my-submission` พร้อม values ครบชุดตาม validation เดิม ไม่ได้ส่งอัตโนมัติเมื่อบันทึกร่าง ส่งสำเร็จล้างร่างและปลดการจองไฟล์ใน transaction เดียวกัน ถ้าส่งไม่ผ่านยังเก็บร่างไว้
- DELETE ใช้ทิ้งร่างโดยไม่ลบ submission และปล่อยไฟล์ staged กลับสู่นโยบาย TTL ปกติ ทำซ้ำได้ หัวข้อปิดแล้วอ่าน/ทิ้งร่างได้ แต่บันทึกร่างเพิ่มหรือส่งงานไม่ได้
- ต้องมี assignment จึงอ่าน/เขียน/ลบร่างได้ เมื่อถอด assignment ร่างและการจองไฟล์จะถูกลบตาม foreign key ไม่มีสิทธิ์เข้าถึงร่างของคนอื่นแม้มีบทบาทจัดการหัวข้อ

### `GET /me/notifications`

Query `limit` default 20 ช่วง 1–100, `before` เป็น UUID จากหน้าก่อน, `unread_only=true|false` คืน `data` ดังนี้:

```json
{
  "items": [
    {
      "notification_id": "01900000-0000-7000-8000-000000000002",
      "topic_id": "01900000-0000-7000-8000-000000000003",
      "title": "รายงานประจำเดือน",
      "kind": "due_soon",
      "due_date": "2026-12-17",
      "read_at": null,
      "created_at": "2026-12-10T06:00:00Z"
    }
  ],
  "unread_count": 1,
  "next_cursor": null
}
```

ชนิดแจ้งเตือน: `assigned` งานที่ได้รับมอบหมาย, `deadline_changed` กำหนดส่งเปลี่ยน, `due_soon` งานที่ยังไม่ส่งและถึงกำหนดวันนี้ถึงอีก 7 วันรวมวันปลายทาง, `overdue` งานที่ยังไม่ส่งและเลยกำหนด ใช้วันตาม Asia/Bangkok

การแจ้งเตือนอยู่ภายในระบบ สร้างงานที่ได้รับมอบหมายและการเตือนวันส่งเมื่ออ่าน inbox รองรับ assignment เดิมโดยไม่ต้อง backfill ล่วงหน้า และใช้ event key ป้องกันซ้ำเมื่อ refresh หรือเรียกพร้อมกัน การเปลี่ยนวันส่งบันทึกใน transaction ที่แก้หัวข้อ frontend เรียก inbox เมื่อเปิดแอปหรือ polling เพื่ออัปเดต badge

รายการเรียง UUID จากใหม่ไปเก่าและแบ่งหน้าด้วย cursor `unread_count` นับทั้งหมดตามสิทธิ์ ไม่ใช่จำนวนในหน้านั้น ส่งงานแล้วหรือเปลี่ยนวันส่งจะไม่แสดง reminder เก่าที่ไม่เกี่ยวข้อง เมื่อถอด assignment จะไม่เห็นแจ้งเตือนหัวข้อนั้น

ทำเครื่องหมายอ่านแล้วด้วย `POST /me/notifications/{notification_id}/read` ไม่มี body ตอบ `200` แบบไม่มี data ทำซ้ำได้ การส่ง UUID ของผู้อื่นหรือ UUID ที่ไม่มีตอบ `404`

### หน้าแรกและประวัติ

`GET /home` เพิ่ม `my.near_due_count` เป็นจำนวนงานเปิดของตนที่ยังไม่ส่งและถึงกำหนดวันนี้ถึงอีก 7 วัน เป็นส่วนหนึ่งของ `my.counts.pending_count` ใช้ `my.pending_topics` แสดงชื่อหัวข้อและกำหนดส่ง ครูทั่วไปยังมี `overview: null`

`GET /me/submissions` และ `GET /me/files.zip` เพิ่ม query `semester=1|2` และ `division=aca|bud|per|gen` ไม่ส่งคือทุกภาค/ทุกฝ่าย ใช้ร่วมกับ `year` เดิมได้ ถ้าฝ่ายไม่พบได้รายการว่างหรือ ZIP ว่าง การค้นประวัติยังรองรับ `q` เดิม ข้อมูลทั้งหมดเป็นของผู้ใช้จาก session เท่านั้น

ฐานข้อมูลเดิมเพิ่มตาราง `submission_drafts`, `draft_files`, `notifications` ด้วย `go run ./cmd/migrate -personal-only` ก่อนใช้ API รุ่นนี้ คำสั่งเพิ่มเฉพาะตารางใหม่โดยไม่เรียกชุดซ่อมข้อมูล legacy ฐานข้อมูลว่างใช้ `go run ./cmd/migrate` ตามปกติ runtime role ต้องมีสิทธิ์ CRUD บนตารางใหม่ การตอบข้อมูลส่วนตัวใหม่ใช้ `Cache-Control: private, no-store`

สำหรับฐานข้อมูลเดิมที่มีตารางแล้ว ให้รัน `go run ./cmd/migrate -field-types-only` ก่อนใช้ `multichoice` หรือ `link` เพื่อขยาย `topic_fields.type` และปรับ CHECK คำสั่งนี้รันซ้ำได้และไม่แก้คำตอบหรือรายชื่อผู้ต้องส่ง ชื่อเดิม `-link-fields-only` ยังใช้ได้ ฐานข้อมูลว่างใช้ migration ปกติซึ่งรวมการเปลี่ยนแปลงนี้แล้ว

ถ้า API เชื่อมด้วย role แยก เช่น `sdms_app` ต้องตั้งสิทธิ์ของ role นั้นหลังเพิ่มตารางด้วย `go run ./cmd/migrate -permissions-only -runtime-role sdms_app` โดยใช้ migration connection ที่เป็นเจ้าของตาราง/มีสิทธิ์ GRANT หรือส่ง `-runtime-role sdms_app` พร้อมคำสั่ง migration ปกติ ระบบให้ CRUD เฉพาะตารางที่ API ใช้ และ SELECT/INSERT บน `audit_logs`; ไม่เปิดสิทธิ์ให้ PUBLIC/anon/authenticated การอ่านตารางเดิมได้หรือ login สำเร็จไม่ได้ยืนยันว่ามีสิทธิ์บนตารางใหม่ครบ

## Flow แนะนำสำหรับ frontend

### ร่าง → ส่งงานจริง

1. โหลด `GET /topics/{topic_id}/my-submission` เพื่ออ่านฟอร์มและคำตอบจริง และ `GET /topics/{topic_id}/my-draft` เพื่อกู้ร่างส่วนตัว
2. ถ้าไม่มีร่าง เริ่มด้วย `revision: 0`; ถ้ามีร่าง ใช้ `draft.values` และ `draft.revision` ล่าสุด
3. อัปโหลดไฟล์ด้วย `POST /uploads` แล้วใส่ UUID ใน values ของช่องไฟล์ จากนั้น `PUT /topics/{topic_id}/my-draft` พร้อม values ของร่างทั้งชุด
4. เก็บ revision ใหม่จาก response ทุกครั้ง และรอ autosave ครั้งก่อนจบก่อนส่งครั้งถัดไป หากได้ `409` ให้โหลดร่างล่าสุดและให้ผู้ใช้ตรวจความต่างก่อนบันทึกใหม่
5. เมื่อผู้ใช้กดส่งจริง เรียก `PUT /topics/{topic_id}/my-submission` พร้อม values ครบชุด หาก validation ไม่ผ่าน ร่างเดิมยังอยู่
6. ส่งสำเร็จแล้ว refresh สถานะงาน หน้าแรก และ inbox ร่างถูกล้างอัตโนมัติ ไฟล์ในคำตอบเปลี่ยนเป็น attached

### Inbox และรหัสผ่าน

- เรียก `GET /me/notifications?limit=20` เมื่อเปิดแอปหรือ polling ตามต้องการ ใช้ `unread_count` แสดง badge และส่ง `before=next_cursor` เมื่อโหลดหน้าต่อไป
- เมื่อเปิดอ่านรายการ เรียก `POST /me/notifications/{notification_id}/read` แล้ว refresh badge การอ่านไม่ต้องส่ง user UUID
- หลัง `POST /me/password` สำเร็จ ให้ล้างข้อมูลผู้ใช้ใน state ของ frontend และกลับหน้า login เพราะทุก session ถูกยกเลิกแล้ว
- เมื่อ request ใดได้ `401` ให้กลับไป login; `409` ของร่างต้องโหลด revision ใหม่ ส่วน `409` ของการส่งงานให้ตรวจว่าหัวข้อปิดแล้วหรือไม่

### สร้างหรือแก้หัวข้อ

1. โหลด `GET /divisions` และ `GET /users`
2. ใช้เฉพาะผู้ใช้จาก `GET /users` ที่มี `is_topic_assignee_eligible: true` เป็นตัวเลือก รวมทั้งหัวหน้าฝ่ายและผู้บริหารที่ไม่ใช่แอดมิน
3. ส่ง UUID ที่เลือกทั้งหมดใน `assignee_ids` ตอน `POST /topics`
4. หน้าแก้ไขโหลด `GET /topics/{topic_id}` และตั้งค่าตัวเลือกจาก `data.topic.assignee_ids`
5. ตอนบันทึก `PATCH /topics/{topic_id}` ให้ส่งรายชื่อฉบับเต็ม
6. หากได้ `409` ตอนแก้รายชื่อ ให้โหลดข้อมูลใหม่และไม่อนุญาตให้ถอดผู้ที่ส่งแล้ว

### ส่งคำตอบที่มีไฟล์

1. โหลด `GET /topics/{topic_id}/my-submission`
2. อัปโหลดแต่ละไฟล์ด้วย `POST /uploads`
3. นำ `data.file_id` จาก upload response ใส่ใน array ของ field ชนิด `file`
4. ส่ง `PUT /topics/{topic_id}/my-submission`
5. เมื่อแก้ submission ให้ส่ง UUID ของไฟล์ที่ต้องการคงไว้ทั้งหมด

### ส่งคำตอบที่เป็นลิงก์

1. เมื่อ `field.type === "link"` ให้แสดงช่อง URL และส่ง string ใน `values[field.field_id]` โดยข้ามขั้นตอนอัปโหลด
2. บันทึกด้วย `PUT /topics/{topic_id}/my-draft` หรือส่งด้วย `PUT /topics/{topic_id}/my-submission` ตามเดิม
3. หน้าอ่านคำตอบและตารางแสดง URL จาก `values` เป็นลิงก์เปิดแหล่งต้นทาง เช่น `<a target="_blank" rel="noopener noreferrer">` โดยใช้ text content และตรวจ HTTP/HTTPS ก่อนสร้างลิงก์
4. แจ้งผู้ส่งให้แชร์ไฟล์แก่ผู้ตรวจงานที่ต้นทาง ระบบไม่เปลี่ยนสิทธิ์ Google Drive และไม่ทำสำเนาไฟล์

### อ่าน response จาก browser

เมื่อ frontend เรียก API ผ่าน origin เดียวกัน ใช้ base path `/api` และส่ง session cookie ไปพร้อม request:

```javascript
async function requestJSON(path, options = {}) {
  const response = await fetch(`/api${path}`, {
    ...options,
    credentials: "include",
  });
  const body = await response.json();

  if (!response.ok) {
    const error = new Error(body.message);
    error.status = response.status;
    throw error;
  }

  return body;
}

await requestJSON("/auth/login", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({
    username: "teacher.one",
    password: "safe-password",
  }),
});

const { data: profile } = await requestJSON("/me");
const { data: users } = await requestJSON("/users");

// ใช้ UUID ของไฟล์ staged ที่ต้องการลบ
// Delete สำเร็จมีเพียง status และ message
await requestJSON("/uploads/0199d6d0-bec9-7aa0-b2d8-96dc6fb50002", {
  method: "DELETE",
});
```

การอ่าน array ใช้ `body.data` เช่น `/users`, `/years`, `/divisions` และ `/me/pending`; การอ่านรายละเอียดหัวข้อใช้ `body.data.topic` และตารางคำตอบใช้ `body.data.rows`

helper นี้ใช้กับ JSON endpoints ส่วน `/files/{file_id}`, `/me/files.zip`, `/executive/reports/export`, `/divisions/{code}/reports/export` และ import templates ให้อ่าน success response เป็นไฟล์ตาม Content-Type; ถ้า request ไม่สำเร็จให้อ่าน JSON error เพื่อแสดง `message`

สำหรับ upload ให้ส่ง `FormData` โดยไม่กำหนด `Content-Type` เอง เพื่อให้ browser สร้าง multipart boundary ให้ถูกต้อง
