package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/store"
)

// cmdCost: cera cost [실행 번호] [--json]. 꿀(작업자)·밀랍(판단 호출) 토큰을 보여 준다.
func cmdCost(args []string) error {
	project, err := needProject()
	if err != nil {
		return err
	}
	params := map[string]any{"project": project}
	asJSON := false
	for _, a := range args {
		if a == "--json" {
			asJSON = true
			continue
		}
		n, err := strconv.ParseInt(a, 10, 64)
		if err != nil || n <= 0 {
			return fmt.Errorf("실행 번호가 아닙니다: %s", a)
		}
		params["run"] = n
	}
	var v daemon.CostView
	if err := call(time.Minute, "cost.get", params, &v); err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(v)
	}
	if v.Run.RunID != 0 {
		fmt.Printf("실행 #%d\n", v.Run.RunID)
		printCost(v.Run)
		fmt.Println()
	}
	fmt.Println("프로젝트 전체")
	printCost(v.Project)
	if l := v.Limits; l != nil {
		fmt.Printf("\nCodex 사용 한도: %d시간 %.0f%%, 주간 %.0f%% (주간 초기화 %s)\n",
			l.PrimaryWindowMin/60, l.PrimaryPercent, l.WeeklyPercent, time.Unix(l.WeeklyResets, 0).Format("01-02 15:04"))
	}
	fmt.Println("\n토큰 = 입력 + 캐시 쓰기 + 캐시 읽기 + 출력. 작업자 기록은 15초마다 읽습니다.")
	return nil
}

func printCost(c store.Cost) {
	all := c.Wax.Total + c.Honey.Total
	pct := func(n int64) string {
		if all == 0 {
			return "-"
		}
		return fmt.Sprintf("%.1f%%", float64(n)*100/float64(all))
	}
	fmt.Printf("  꿀(작업자)       %12s  %6s  세션 %d\n", num(c.Honey.Total), pct(c.Honey.Total), c.Honey.Calls)
	fmt.Printf("  밀랍(판단 호출)  %12s  %6s  호출 %d\n", num(c.Wax.Total), pct(c.Wax.Total), c.Wax.Calls)
	fmt.Printf("    캐시 아닌 입력 %s, 출력 %s, 캐시 읽기 %s, 캐시 쓰기 %s\n",
		num(c.Wax.Input+c.Honey.Input), num(c.Wax.Output+c.Honey.Output), num(c.Wax.CacheRead+c.Honey.CacheRead), num(c.Wax.CacheWrite+c.Honey.CacheWrite))
	ids := make([]int64, 0, len(c.ByTask))
	for id := range c.ByTask {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		fmt.Printf("    작업 #%d  %s\n", id, num(c.ByTask[id].Total))
	}
}

func num(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
