// cera: 데몬과 CLI를 함께 담은 단일 실행 파일.
package main

import (
	"fmt"
	"os"
)

var version = "0.0.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Println("cera", version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "cera: 아직 없는 명령입니다: %s\n", os.Args[1])
		os.Exit(2)
	}
}

func usage() {
	fmt.Println(`사용법: cera <명령>

명령(구현 예정):
  daemon [stop|status]   데몬 띄우기, 멈추기, 상태
  init [<폴더>]          프로젝트 등록
  plan "<목표>"          계획 만들기
  run | stop             실행 시작, 멈춤
  status [--json]        작업마다 한 줄
  report <task> ...      작업자가 결과 보고
  send <task> "<글>"     작업자에게 프롬프트 보내기
  approve|reject <task>  승인, 반려
  cost [--json]          토큰, 비용, 대기 시간
  version                버전`)
}
