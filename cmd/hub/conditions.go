package main

import (
 "fmt"
 "sort"
 "strconv"
 "strings"
 "github.com/rfmoscowsind/ARM-Cluster/internal/protocol"
)

type Condition struct {
 Severity string `json:"severity"`
 Message string `json:"message"`
}

func conditions(state string,s *protocol.Sample) []Condition{
 out:=[]Condition{}
 add:=func(level,msg string){out=append(out,Condition{level,msg})}
 switch state {case "never seen":add("info","Awaiting first telemetry sample");case "stale":add("warning","Telemetry delayed");case "offline telemetry":add("critical","Telemetry unavailable; device reachability is not established")}
 if s==nil{return out}
 maxWear:=uint64(0)
 for _,part:=range strings.Fields(s.Lifetime){n,e:=strconv.ParseUint(part,0,8);if e==nil&&n<=11&&n>maxWear{maxWear=n}}
 switch {case maxWear==11:add("critical","Last reported eMMC endurance exceeds estimated lifetime");case maxWear==10:add("warning","Last reported eMMC endurance estimate: 90–100% used")}
 pre,e:=strconv.ParseUint(strings.TrimSpace(s.PreEOL),0,8);if e==nil&&(pre==2||pre==3){add("warning",fmt.Sprintf("Last reported eMMC pre-EOL code: 0x%02x",pre))}
 if state!="fresh"{return out}
 if s.DiskTotal>0&&float64(s.DiskUsed)/float64(s.DiskTotal)>=.95{add("critical","Root filesystem usage ≥95%")}else if s.DiskTotal>0&&float64(s.DiskUsed)/float64(s.DiskTotal)>=.85{add("warning","Root filesystem usage ≥85%")}
 names:=[]string{};for name,status:=range s.Services{if status=="failed" && s.At-s.ServicesAt<=60000{names=append(names,name)}};sort.Strings(names)
 for _,name:=range names{add("warning","Reported failed service: "+name)}
 return out
}
