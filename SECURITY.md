# Security Policy

## Supported Versions

보안 패치는 최신 `main` 브랜치 및 최신 컨테이너 이미지(`ghcr.io/ttukttakttukttak/owntrack-lite:latest`) 기준으로 제공됩니다.

| Version | Supported |
| :--- | :--- |
| `main` / `:latest` | :white_check_mark: |
| 이전 버전 / 태그 | :x: |

## Reporting a Vulnerability

보안 취약점을 발견하신 경우 공개 이슈로 등록하지 말고 **GitHub Security Advisories**의 비공개 취약점 제보 기능(Security 탭 → Report a vulnerability)을 통해 신고해 주세요.

제보 시 다음 정보를 함께 포함해 주시면 빠른 확인에 도움이 됩니다.
- 취약점 요약 및 영향 범위
- 재현 절차 또는 최소 PoC
- 사용 중인 이미지 태그 및 관련 환경변수 설정(시크릿 값은 반드시 제거)

## Deployment Security Checklist

운영 환경에 외부 공개로 배포할 때는 다음 항목을 확인하세요.
- `API_TOKEN`을 충분히 긴 랜덤 값(`openssl rand -hex 24`)으로 설정
- `AUTH_USER` / `AUTH_PASS` 및 `SESSION_SECRET` 설정 (`AUTH_PASS`는 `hash-password` 서브커맨드로 생성한 `Argon2id` 해시 사용 권장; 신뢰 가능한 SSO 앞단에서만 비활성화)
- `TRUST_PROXY_AUTH`는 내부 방화벽으로 직접 포트 접근이 차단된 신뢰 프록시(Authentik 등) 뒤에서만 `true`로 설정
- Cloudflare를 거치지 않는 환경에서는 리버스 프록시에서 클라이언트가 임의로 보낸 `CF-Connecting-IP` · `True-Client-IP` 헤더를 제거하거나 덮어쓰도록 설정
- Authentik Proxy Provider 사용 시 `/api/.*` 전체를 예외로 열지 말고 OwnTracks 수신 경로(`POST` 전용) 및 필요한 공개 공유 경로만 등록 ([docs/deployment.md](./docs/deployment.md) 참고)
- 위치 공유 링크(`/sharing/:slug`)에 민감한 기간이 포함된다면 비밀번호 보호 및 만료 시각 설정
