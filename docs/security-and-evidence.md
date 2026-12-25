# 보안 설계 및 디지털 증빙(RFC 3161 TSA) 가이드

---

## 1. 보안 아키텍처

### 1.1 인증 및 세션
- **웹 UI 인증 모드**:
  - `session`: `AUTH_USER`/`AUTH_PASS` 로그인 시 발급되는 HMAC-SHA256 서명 쿠키(`HttpOnly`, `SameSite=Lax`, HTTPS 환경 `Secure`, 유효기간 7일).
  - `authentik`: `TRUST_PROXY_AUTH=true`일 때 앞단 프록시 인증 헤더(`X-authentik-username`, `Remote-User`, `X-Forwarded-User`) 신뢰.
  - `basic` / `token`: API 호출용 Basic Auth 또는 `API_TOKEN` 지원.
  - `none`: `AUTH_USER`/`AUTH_PASS`가 모두 비어 있는 경우(외부 SSO 전용 구성).
- **비밀번호 해시 저장 (`AUTH_PASS`)**: OWASP 1순위 권장 **Argon2id**(`$argon2id$v=19$m=19456,t=2,p=1$<salt_b64>$<hash_b64>`, 동시 검증 2건 세마포어로 OOM DoS 방어)를 기본으로 사용하며, 기존 `pbkdf2$210000$...` / `pbkdf2_sha256$...` 해시 및 평문과도 하위 호환됩니다. Docker Compose의 `$` 변수 치환을 피할 수 있도록 작은따옴표(`AUTH_PASS='...'`) 또는 `:` 구분자(`--colon`)도 지원하며, 손상/잘린 해시는 평문으로 폴백하지 않고 인증을 거부합니다.
  ```bash
  # 기본 (Argon2id)
  printf '%s\n' '원하는비밀번호' | docker run --rm -i ghcr.io/ttukttakttukttak/owntrack-lite:latest hash-password
  # '$' 치환 회피 (':' 구분자) 또는 PBKDF2 선택
  printf '%s\n' '원하는비밀번호' | docker run --rm -i ghcr.io/ttukttakttukttak/owntrack-lite:latest hash-password --colon
  printf '%s\n' '원하는비밀번호' | docker run --rm -i ghcr.io/ttukttakttukttak/owntrack-lite:latest hash-password --algo pbkdf2
  ```
- **타이밍 공격 방어**: 모든 비밀번호·토큰·세션 서명 검증에 `crypto/subtle.ConstantTimeCompare` 사용.
- **브루트포스 제한**: 로그인(`/api/auth/login`) 및 공유 링크 비밀번호 잠금 해제(`/api/sharing/{slug}/unlock`)에 IP별(공유는 `IP|slug`) **5분당 10회 실패 제한** 적용. 메모리 누적 방지를 위해 엔트리 1,000건 초과 시 만료 항목 자동 정리.
- **CSRF 방어**: 쿠키(`session`) 기반 상태 변경 요청(`POST`/`PUT`/`DELETE`)과 로그아웃(`/api/auth/logout`), 공유 링크 잠금 해제(`/api/sharing/{slug}/unlock`)에 대해 `Sec-Fetch-Site`(`same-origin` / `none`만 허용) 및 `Origin` 헤더를 검사해 교차 출처 요청을 `403`으로 차단.

### 1.2 외부 IP 추출 및 스푸핑 방지 (`internal/owntracks/handler.go`)
- 직접 연결 상대(`RemoteAddr`)가 사설망/로컬 프록시이거나 `TRUST_PROXY_AUTH=true`인 경우에만 `CF-Connecting-IP`, `True-Client-IP`, `X-Forwarded-For`, `X-Real-IP` 헤더를 신뢰합니다.
- `X-Forwarded-For`는 **오른쪽→왼쪽 순서**로 파싱해 클라이언트가 왼쪽에 위조 삽입한 IP가 속도 제한 우회나 `client_ip` 스푸핑에 악용되지 않도록 방어합니다.
- 단일 요청당 위치 배열 최대 건수(`2000건`) 제한 및 위도(`-90~90`)·경도(`-180~180`) 유한 범위 검증을 수행합니다.
- 루프백, 사설망(RFC 1918), 링크로컬, 멀티캐스트, CGNAT(`100.64.0.0/10`) IP는 제외하고 **공인 라우팅 가능한 외부 IP만** `client_ip`에 기록합니다.

### 1.3 HTTP 보안 헤더 및 출력 안전성
- `Content-Security-Policy`: `script-src 'self'`, `frame-ancestors 'none'`, `connect-src 'self'`, 허용된 지도 타일 도메인만 `img-src` 허용.
- `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy: geolocation=(), camera=(), microphone=()`, `X-Robots-Tag: noindex, nofollow`.
- 기본 Same-Origin (와일드카드 CORS 미사용).
- CSV 내보내기 시 `=`, `+`, `-`, `@`, `\t`, `\r`로 시작하는 셀 앞에 `'`를 붙여 **수식 인젝션** 방지.
- 요청 로그 출력 시 쿼리스트링의 `api_key`, `token` 값을 `***`로 마스킹.
- 수신 로그 레벨(`LOG_INGEST`)은 기본값 `error`로 정상 위치 수신 시 좌표·Wi-Fi·IP를 로그에 남기지 않으며, `info` 모드에서도 식별·시각 요약만 남기고 민감 필드는 제외합니다. (`debug`에서만 전체 텔레메트리 출력)

### 1.4 Docker 컨테이너 하드닝
- `read_only: true` (루트 파일시스템 읽기 전용, `/tmp`만 `noexec,nosuid` `tmpfs` 마운트)
- `security_opt: [no-new-privileges:true]`
- `cap_drop: [ALL]` + 시작 시 `/data` 권한 조정 및 `su-exec` 강등에 필요한 최소 권한(`CHOWN`, `FOWNER`, `SETUID`, `SETGID`, `DAC_OVERRIDE`)만 허용
- 보안 패치가 반영된 고정 베이스 이미지(`node:24.24.0-alpine3.25`, `golang:1.27.5-alpine3.25`, `alpine:3.25.1`)
- `json-file` 로그 로테이션(`max-size: 10m`, `max-file: 3`)

---

## 2. 위치 공유 링크 보안 (`/sharing/:slug`)

- **3가지 공유 모드**:
  - `live`: 최신 위치(및 선택적으로 최근 `live_trail_hours`시간 경로, 최대 168시간)
  - `history`: 지정된 `from_tst` ~ `to_tst` 기간 내 과거 데이터
  - `live_and_history`: 실시간 위치 + 지정 시작 시각 이후 과거 이력
- **비밀번호 보호**:
  - **Argon2id** (`m=19456`, `t=2`, `p=1`, 16바이트 랜덤 솔트, 동시 검증 2건 제한) 해시 저장. 기존 `pbkdf2_sha256` 해시와도 검증 호환됩니다.
  - 잠금 해제 쿠키는 `owntrack_share_<slug>` 이름으로 `/api/sharing/<slug>` 경로에 스코프되며, `SharePasswordVersion`(해시 지문)이 포함되어 **비밀번호 변경 시 기존 열람 쿠키가 즉시 무효화**됩니다.
- **민감 정보 자동 제거**:
  - 공개 API(`live`, `timeline`)는 서버 측에서 `wifi_id`, `ssid`, `bssid`, `client_ip`, `source`, `source_id` 및 `wifi_summary`를 제거합니다.
  - `show_places=false`면 장소명을 숨기며, `allow_advanced_layers=true && show_places=true`일 때만 Wi-Fi 규칙을 제거한 반경 정보(`/places`)를 제공합니다.

---

## 3. 디지털 증빙 및 RFC 3161 TSA 봉인

### 3.1 무결성 확보 구조
1. **서버 수신 시각(`received_at`) 및 공인 외부 IP(`client_ip`) 별도 기록**: 기기 전송 시각(`tst`)과 독립적으로 서버가 실제 수신한 UTC 시각과 외부 IP를 함께 저장합니다.
2. **정규화 해시(`CanonicalPointsJSON`)**: 주소 캐시(`geocode_cache`) 같은 가변 표시 라벨을 제외한 원본 필드만 결정적 JSON으로 직렬화해 SHA-256 해시를 계산합니다. 따라서 추후 주소가 한글로 업그레이드되어도 기존 봉인은 깨지지 않습니다.
3. **일일 해시 체인(`DailyManifest`)**:
   ```json
   {
     "day": "2026-12-24",
     "tz": "Asia/Seoul",
     "from_tst": 1798038000,
     "to_tst": 1798124399,
     "point_count": 5673,
     "points_sha256": "...",
     "prev_manifest_sha256": "..."
   }
   ```
   이전 봉인 날짜의 `manifest_sha256`을 다음 날 매니페스트에 포함해 사후 수정·삭제·삽입 시 체인 불일치가 드러납니다.
4. **프라이버시 보존 TSA 요청**: 외부 무료 공인 TSA에는 **32바이트 SHA-256 해시만** 전송하며, 좌표·Wi-Fi·주소 등 어떤 위치 데이터도 외부로 전송하지 않습니다.
   - 폴백 순서: 사용자 `TSA_URL`(설정 시) → `http://timestamp.digicert.com` → `http://timestamp.sectigo.com` → `https://freetsa.org/tsr`

### 3.2 절대 시각 기반 자동 봉인 스케줄러 (`AUTO_TSA_TIME`)
- 기존 상대 주기(`1h` 티커) 대신 `TZ` 기준 지정된 절대 시각(기본 `00:05`)에 하루 1회 전일 데이터를 봉인합니다.
- 자정 직후 늦게 도착하는 전일 `23:59:xx` 포인트를 5분간 기다린 뒤 봉인해 누락을 방지합니다.
- 네트워크/TSA 장애 등 일시적 실패 시 **15분 후 자동 재시도**합니다.
- 컨테이너가 `AUTO_TSA_TIME` 이후에 기동된 경우 기동 10초 뒤 미봉인 전일 데이터가 있는지 확인해 즉시 봉인하고 다음 날 `AUTO_TSA_TIME`을 예약합니다.
- 과거 미봉인 날짜는 `/report` 화면의 백필 버튼(`/api/proofs/backfill`)으로 오래된 날부터 2.5초 간격으로 안전하게 일괄 봉인할 수 있습니다. (연속 5회 실패 시 안전 중단)

### 3.3 실시간 변조 검증 (`VerifyDayProof`)
`/report` 또는 `/api/proofs` 조회 시 다음 항목을 실시간 검증합니다.
- DB에서 해당 일자 원본 포인트를 다시 읽어 `CanonicalPointsJSON` 해시가 `points_sha256`과 일치하는지 확인
- 포인트 건수가 `point_count`와 일치하는지 확인
- 저장된 `.tsr` 응답이 유효한 ASN.1 DER `TimeStampResp`(PKIStatus `0`/`1`)이며 `manifest_sha256`을 포함하는지 확인
- 결과 상태: `verified` | `tampered` | `unsealed` | `no_tsr`

### 3.4 원클릭 증빙 패키지 (`.zip`) 구성
`/api/evidence/bundle` 다운로드 시 아래 파일이 묶여 생성됩니다.
- `raw_points.csv` / `raw_points.json` (리포트 해시와 100% 일치)
- `MAP_VIEWER.html` (설치 없이 브라우저로 여는 단독 지도 뷰어)
- `daily_seals/<YYYY-MM-DD>_points.json`, `*_manifest.json`, `*.tsr` (사전 일일 봉인 세트)
- `SHA256SUMS.txt` (표준 SHA-256 체크섬 목록)
- `SHA256SUMS.txt.tsr` (패키지 발급 시점 실시간 TSA 서명 영수증)
- `VERIFY.txt` / `VERIFY_GUIDE.html` (오프라인 검증 안내서)

### 3.5 패키지 검증 명령어

**Linux / macOS**
```bash
sha256sum -c SHA256SUMS.txt
openssl ts -reply -in SHA256SUMS.txt.tsr -text
openssl ts -verify -data SHA256SUMS.txt -in SHA256SUMS.txt.tsr -CAfile /etc/ssl/certs/ca-certificates.crt
```

**Windows PowerShell**
```powershell
Get-Content SHA256SUMS.txt | ForEach-Object {
  if ($_ -match '^([0-9a-fA-F]{64})\s+(.+)$') {
    $expected = $matches[1].ToLower()
    $file = $matches[2].Trim()
    $actual = (Get-FileHash $file -Algorithm SHA256).Hash.ToLower()
    if ($actual -eq $expected) { Write-Host "[OK]   $file" -ForegroundColor Green }
    else { Write-Host "[FAIL] $file" -ForegroundColor Red }
  }
}

# 기본 내장 certutil로 서명 인증서 확인
certutil -dump SHA256SUMS.txt.tsr | Select-String -Pattern "DigiCert|Sectigo|FreeTSA|Time|SHA256" -Context 1,1
```
