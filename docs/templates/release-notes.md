# 릴리즈 노트 {{VERSION}}

| 항목 | 내용 |
|---|---|
| **버전** | `{{VERSION}}` |
| **배포일** | `{{DATE}}` |
| **배포 스테이지** | `{{STAGE}}` |
| **배포 커밋** | `{{SHA}}` |
| **비교 범위** | `{{PREV_TAG}}...{{SHA}}` |

---

## ✨ 주요 신기능

{{FEAT_SECTION}}

## 🐛 버그 수정

{{FIX_SECTION}}

## 🎨 UI / UX 개선

{{UI_SECTION}}

## ♻️ 리팩터링 · 인프라 · 문서

{{MAINT_SECTION}}

## ⚠️ 운영 · 롤백 참고사항

- **롤백 기준 참조**: `{{ROLLBACK_REF}}`
- 본 릴리즈 노트는 `docs/templates/release-notes.md` 템플릿과 `.github/workflows/release-notes.yml` 워크플로로 자동 생성되었습니다.
- 배포 후 이상 징후가 확인되면 직전 배포 태그(`{{ROLLBACK_REF}}`)로 즉시 롤백하고 후속 케이스를 등록해 주세요.
