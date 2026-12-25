# OwnTrack Lite 문서 안내

OwnTrack Lite의 시스템 아키텍처, Docker 배포, 보안 설계 및 디지털 증빙(RFC 3161 TSA) 검증 절차를 주제별로 정리한 문서입니다.

| 문서 | 내용 |
| :--- | :--- |
| [architecture.md](./architecture.md) | 전체 아키텍처, 모듈/파일 구조, SQLite 스키마, 타임라인/자동 체류/스파이크 보정 엔진, 역지오코딩 파이프라인, HTTP API 전체 명세, 데이터 흐름 |
| [deployment.md](./deployment.md) | Docker 전용 배포 가이드(GHCR / 소스 빌드), 환경변수 전체 표, 볼륨/권한, 리버스 프록시·Authentik 연동, OwnTracks 앱 설정, Photon 사이드카, 백업·복구, 트러블슈팅 |
| [security-and-evidence.md](./security-and-evidence.md) | 인증·세션·CSRF·IP 스푸핑 방어, 위치 공유 링크 보안, RFC 3161 TSA 일일 자동 봉인(`AUTO_TSA_TIME`), 해시 체인 및 증빙 패키지(`.zip`) 검증 명령어 |

빠른 시작과 주요 기능 요약은 루트 [README.md](../README.md)를 참고하세요.
