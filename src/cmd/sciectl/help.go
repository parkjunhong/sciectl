package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

func printErrorBox(binName, cause string) {
	if strings.TrimSpace(cause) == "" {
		return
	}
	sep := strings.Repeat("=", 80)
	if _, err := fmt.Fprintf(os.Stderr, "\n%s\n - %-10s: %s\n - %-10s: %s\n%s\n", sep, "filename", binName, "cause", cause, sep); err != nil {
		return
	}
}

func printHelp(w io.Writer, binName, subcmd string) {
	var text string
	switch subcmd {
	case "install":
		text = fmt.Sprintf(`
📦 사용법 (Usage - install):
  %s [install] [options]
  %s install --help

📝 설명 (Description):
  카탈로그(목적별 환경 묶음) 또는 개별 컴포넌트(커스텀 도구, 인스톨러, 커맨드, SSH 키)를
  리눅스 패키지 매니저(dnf/apt/pacman) 방식의 단일 트랜잭션 파이프라인으로 일괄 설치합니다.
  - 대상 없이 TTY에서 실행하면 TUI Catalogs 탭으로 진입합니다 (--no-tui 시 텍스트 대화형 메뉴 폴백).
  - 여러 카탈로그를 동시에 지정하면 항목을 자동 병합 및 중복 제거하여 한 번에 실행합니다.

⚙️  주요 옵션 (Options - Long Option 전용):
  --catalog <ID[,ID2...]>       설치할 카탈로그 ID 지정 (복수 지정 또는 콤마 구분 가능)
  --tool <CAT/NAME[,...]>       특정 CLI 도구 단독/추가 설치 (예: git/git-commit)
  --installer <NAME[,...]>      특정 인스톨러 단독/추가 실행 (예: install-temurin-25-jdk, install-htop)
  --command <NAME[,...]>        특정 사후 명령어 단독/추가 실행 (예: firewall-cmd-set-priority)
  --ssh-key <NAME[,...]>        특정 SSH 공개키 단독/추가 등록 (예: ymtech-internal, letsencrypt)
  --only <STEPS>                지정한 단계만 선택 실행 (콤마 구분)
                                (허용값: sudoers,remove-packages,install-packages,default-opts,
                                 installers,tools,commands,ssh-key)
  --skip <STEPS>                지정한 단계를 제외하고 실행 (콤마 구분)
  --user <USERNAME>             sudoers 등록 대상 사용자 계정 지정 (미지정 시 현재 사용자)
  --target <local|global>       CLI 도구 설치 경로 (local: ~/.local/bin, global: /usr/local/bin, 기본값: local)
  --local                       로컬 저장소 파일 우선 사용 (기본값: 원격 GitHub 최신 정보 사용)
  --remote                      원격 GitHub 저장소(Raw URL) 사용 (기본 동작)
  --repo-dir <PATH>             --local 사용 시 로컬 shellscripts 저장소 루트 경로 명시
  --tui / --no-tui              4탭 TUI 대시보드 강제 진입 또는 텍스트 메뉴 폴백
  --no-update                   자가 업데이트(Self-Update) 건너뛰기
  --force-update                원격 저장소 최신 버전으로 강제 자가 업데이트
  --yes                         모든 확인 프롬프트(y/n) 자동 승인 (무인 자동화 설치)
  --force                       기존 설치된 CLI 도구/자동완성 파일 확인 없이 강제 업데이트
  --dry-run                     실제 설치 없이 병합된 트랜잭션 실행 계획(Transaction Summary)만 출력
  --all                         선택한 카탈로그의 모든 단계 및 기본 환경 3종 설정 적용
  --no-default-opts             기본 환경 3종(~/.local/bin PATH, git 프롬프트, vimrc) 설정 생략
  --version                     sciectl 버전 정보 출력
  --help                        install 서브커맨드 도움말 출력
`, binName, binName)
	case "list":
		text = fmt.Sprintf(`
📋 사용법 (Usage - list):
  %s list [--type <all|catalogs|tools|installers|commands|keys>] [--installed] [--tool <NAME[,...]>] [--ssh-key <NAME[,...]>] [--target <local|global>] [--orderby <ORDER>] [--local|--remote] [--repo-dir <PATH>]
  %s list --help

⚙️  옵션 (Options):
  --type <TYPE>             조회할 대상 유형 (기본값: catalogs, --installed 시 all)
  --installed               현재 시스템에 설치된 도구 및 등록된 SSH 공개키 목록만 즉시 조회
  --tool <NAME[,...]>       --installed 조회 시 특정 CLI 도구만 필터링
  --ssh-key <NAME[,...]>    --installed 조회 시 특정 SSH 공개키만 필터링
  --target <local|global>   --installed 조회 시 범위 필터 (local | global)
  --orderby <ORDER>         정렬 기준 (id, id/asc, id/desc, time, time/asc, time/desc)
  --local / --remote        로컬 또는 원격 저장소 기준 조회
  --repo-dir <PATH>         로컬 shellscripts 저장소 경로 명시
  --no-update               자가 업데이트 건너뛰기
  --force-update            강제 자가 업데이트
  --version / --help        버전 / 도움말 출력
`, binName, binName)
	case "info":
		text = fmt.Sprintf(`
🔍 사용법 (Usage - info):
  %s info [--catalog <ID[,ID2...]>] [--tool <CAT/NAME[,...]>] [--installer <NAME[,...]>] [--command <NAME[,...]>] [--ssh-key <NAME[,...]>] [--local|--remote] [--repo-dir <PATH>]
  %s info --help
`, binName, binName)
	case "update":
		text = fmt.Sprintf(`
🔄 사용법 (Usage - update):
  %s update [options]
  %s update --help

⚙️  주요 옵션 (Options - Long Option 전용):
  --catalog <ID[,ID2...]>       지정한 카탈로그 내 설치된 도구/SSH키만 업데이트
  --tool <CAT/NAME[,...]>       특정 CLI 도구 업데이트
  --ssh-key <NAME[,...]>        특정 SSH 공개키 최신 내용으로 교체 업데이트
  --target <local|global>       조회/업데이트 범위 필터
  --local / --remote            로컬 / 원격 저장소 기준
  --repo-dir <PATH>             로컬 저장소 경로 명시
  --no-tui                      TUI 대신 텍스트 번호 선택 메뉴로 실행
  --yes / --force / --dry-run   무인 승인 / 강제 덮어쓰기 / 사전 미리보기
  --no-update / --force-update  자가 업데이트 제어
  --version / --help            버전 / 도움말 출력
`, binName, binName)
	case "remove":
		text = fmt.Sprintf(`
🗑️  사용법 (Usage - remove):
  %s remove [options]
  %s remove --help

⚙️  주요 옵션 (Options - Long Option 전용):
  --catalog <ID[,ID2...]>       지정한 카탈로그 내 설치된 도구/SSH키만 제거
  --tool <CAT/NAME[,...]>       특정 CLI 도구 및 연관 파일 제거
  --ssh-key <NAME[,...]>        authorized_keys에서 특정 SSH 공개키 제거
  --target <local|global>       조회/제거 범위 필터
  --local / --remote            로컬 / 원격 저장소 기준
  --repo-dir <PATH>             로컬 저장소 경로 명시
  --no-tui                      TUI 대신 텍스트 번호 선택 메뉴로 실행
  --purge                       도구 자체 생성 데이터/설정도 함께 삭제 (지원 도구 한정)
  --yes / --dry-run             무인 승인 / 사전 미리보기
  --no-update / --force-update  자가 업데이트 제어
  --version / --help            버전 / 도움말 출력
`, binName, binName)
	case "refresh":
		text = fmt.Sprintf(`
🔄 사용법 (Usage - refresh):
  %s refresh [--local|--remote] [--repo-dir <PATH>] [--no-update] [--force-update]
  %s refresh --help
`, binName, binName)
	case "rebuild":
		text = fmt.Sprintf(`
🔧 사용법 (Usage - --rebuild):
  %s --rebuild [--dry-run] [--local|--remote] [--repo-dir <PATH>] [--no-update] [--force-update]

📝 설명 (Description):
  1. --target local 도구의 전역 bash-completion 파일을 사용자별 경로로 이관 보정
  2. 설치된 도구의 bash-completion 버전 누락 또는 불일치 항목을 저장소 최신 버전으로 동기화
  3. --target local 도구의 설치 경로를 ~/bin 에서 ~/.local/bin 으로 이관 보정
`, binName)
	default:
		text = fmt.Sprintf(`
🛠️  사용법 (Usage):
  %s [command] [options]
  %s --help

📝 설명 (Description):
  sciectl (Script, Command, Installer & Environment Controller)은 Go 기반 단일 정적 바이너리로
  목적별 카탈로그(@catalog) 및 개별 도구/인스톨러/커맨드/SSH키를 단일 트랜잭션 파이프라인으로 관리합니다.
  - 단축 옵션(Short Option)은 지원하지 않으며, 전체 옵션명(Long Option)만 사용 가능합니다.
  - TTY 환경에서 인자 없이 '%s' 또는 '--tui'를 실행하면 4탭 통합 TUI 대시보드로 진입합니다.

🧭 명령어 (Commands):
  install     카탈로그 또는 개별 도구/인스톨러/커맨드/SSH키 설치 (기본 명령어)
  update      설치된 CLI 도구 및 등록된 SSH 공개키 업데이트
  remove      설치된 CLI 도구(연관 파일 포함) 및 등록된 SSH 공개키 제거
  list        제공되는 카탈로그, 도구, 인스톨러, 커맨드, SSH키 목록 조회
  info        특정 카탈로그 또는 개별 컴포넌트 상세 조회
  refresh     Bash 자동완성(<TAB>)용 카탈로그 및 컴포넌트 캐시 즉시 최신화

⚙️  공통 옵션 (Common Options):
  --tui                         4탭 통합 TUI 대시보드 실행
  --no-tui                      TUI 대신 텍스트 대화형 메뉴로 폴백
  --rebuild                     설치된 도구의 구성/경로 보정 체인 실행 (asis -> tobe)
  --local / --remote            로컬 또는 원격 저장소 소스 선택
  --repo-dir <PATH>             로컬 shellscripts 저장소 루트 경로 명시
  --no-update                   자가 업데이트(Self-Update) 건너뛰기
  --force-update                원격 저장소 최신 버전으로 강제 자가 업데이트
  --version                     버전 정보 출력
  --help                        도움말 출력
`, binName, binName, binName)
	}
	if _, err := io.WriteString(w, text); err != nil {
		return
	}
}
