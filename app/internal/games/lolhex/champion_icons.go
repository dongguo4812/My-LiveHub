package lolhex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const championIconFailureCooldown = 5 * time.Minute

type ChampionIconManager struct {
	dir string
	lcu MatchHistoryLCU
	client *http.Client
	mu sync.Mutex
	stopMu sync.Mutex
	stopping bool
	queue chan int
	pending map[int]struct{}
	failedUntil map[int]time.Time
	ctx context.Context
	cancel context.CancelFunc
	wg sync.WaitGroup
}

func NewChampionIconManager(dataDir string, client MatchHistoryLCU) (*ChampionIconManager,error) {
	if strings.TrimSpace(dataDir)=="" { return nil,errors.New("champion icon cache directory is required") }
	dir:=filepath.Join(dataDir,"bar_champion_icons")
	if err:=os.MkdirAll(dir,0755);err!=nil{return nil,err}
	return &ChampionIconManager{dir:dir,lcu:client,client:&http.Client{Timeout:10*time.Second},queue:make(chan int,256),pending:make(map[int]struct{}),failedUntil:make(map[int]time.Time)},nil
}

func (m *ChampionIconManager) Start(parent context.Context) error {
	if m==nil||parent==nil{return errors.New("champion icon manager context unavailable")}
	if err:=parent.Err();err!=nil{return err}
	m.mu.Lock();defer m.mu.Unlock()
	if m.stopping{return errors.New("champion icon manager is still stopping")}
	if m.cancel!=nil{return nil}
	m.ctx,m.cancel=context.WithCancel(context.WithoutCancel(parent))
	for i:=0;i<4;i++{m.wg.Add(1);go m.worker(m.ctx)}
	return nil
}

func (m *ChampionIconManager) Stop(ctx context.Context) error {
	if m==nil{return nil};if ctx==nil{return errors.New("champion icon shutdown context required")}
	m.stopMu.Lock();defer m.stopMu.Unlock()
	m.mu.Lock();cancel:=m.cancel
	if cancel==nil{m.mu.Unlock();return nil}
	m.stopping=true
	m.mu.Unlock();cancel()
	done:=make(chan struct{});go func(){m.wg.Wait();close(done)}()
	select{case<-done:
		for { select { case <-m.queue: default: goto queueDrained } }
	queueDrained:
		m.mu.Lock();m.ctx,m.cancel=nil,nil;m.stopping=false;clear(m.pending);m.mu.Unlock();return nil
	case<-ctx.Done():return ctx.Err()}
}

func (m *ChampionIconManager) Schedule(ids []int64) {
	if m==nil{return}
	m.mu.Lock();running:=m.cancel!=nil&&!m.stopping;ctx:=m.ctx;m.mu.Unlock()
	if !running||ctx==nil{return}
	for _,raw:=range ids{
		if raw<=0||raw>2147483647{continue}
		id:=int(raw)
		if _,_,ok:=m.Read(id);ok{continue}
		m.mu.Lock()
		if m.cancel==nil||m.stopping { m.mu.Unlock(); return }
		if _,exists:=m.pending[id];exists||time.Now().Before(m.failedUntil[id]){m.mu.Unlock();continue}
		m.pending[id]=struct{}{}
		select{case m.queue<-id:m.mu.Unlock();default:delete(m.pending,id);m.mu.Unlock()}
	}
}

func (m *ChampionIconManager) Read(id int)([]byte,string,bool){
	if m==nil||id<=0{return nil,"",false}
	path:=filepath.Join(m.dir,strconv.Itoa(id)+".img")
	data,err:=os.ReadFile(path);if err!=nil{return nil,"",false}
	mimeType,_:=detectChampionImageType(data)
	if mimeType==""{_ = os.Remove(path);return nil,"",false}
	return data,mimeType,true
}

func (m *ChampionIconManager) worker(ctx context.Context){
	defer m.wg.Done()
	for{
		select{
		case<-ctx.Done():return
		case id:=<-m.queue:
			_ = m.download(ctx,id)
			m.mu.Lock();delete(m.pending,id);m.mu.Unlock()
		}
	}
}

func (m *ChampionIconManager) download(ctx context.Context,id int)error{
	if _,_,ok:=m.Read(id);ok{return nil}
	var failures []error
	if m.lcu!=nil&&m.lcu.Snapshot().Available{
		result,err:=m.lcu.Get(ctx,fmt.Sprintf("/lol-game-data/assets/v1/champion-icons/%d.png",id))
		if err==nil{
			if writeErr:=m.write(id,result.Body);writeErr==nil{return nil}else{failures=append(failures,writeErr)}
		}else{failures=append(failures,err)}
	}
	urls:=[]string{
		fmt.Sprintf("https://cdn.communitydragon.org/latest/champion/%d/square",id),
		fmt.Sprintf("https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/default/v1/champion-icons/%d.png",id),
	}
	for _,target:=range urls{
		if err:=ctx.Err();err!=nil{return err}
		request,err:=http.NewRequestWithContext(ctx,http.MethodGet,target,nil);if err!=nil{failures=append(failures,err);continue}
		request.Header.Set("User-Agent","Mozilla/5.0 My-LiveHub")
		request.Header.Set("Accept","image/avif,image/webp,image/png,image/jpeg,*/*")
		response,err:=m.client.Do(request);if err!=nil{failures=append(failures,err);continue}
		body,readErr:=io.ReadAll(io.LimitReader(response.Body,8<<20));_ = response.Body.Close()
		if readErr!=nil{failures=append(failures,readErr);continue}
		if response.StatusCode<200||response.StatusCode>=300{failures=append(failures,fmt.Errorf("HTTP %d from %s",response.StatusCode,target));continue}
		if err:=m.write(id,body);err==nil{return nil}else{failures=append(failures,err)}
	}
	m.mu.Lock();m.failedUntil[id]=time.Now().Add(championIconFailureCooldown);m.mu.Unlock()
	return errors.Join(failures...)
}

func (m *ChampionIconManager) write(id int,data []byte)error{
	if _,extension:=detectChampionImageType(data);extension==""{return errors.New("champion icon response is not a supported image")}
	path:=filepath.Join(m.dir,strconv.Itoa(id)+".img")
	return writeHexBytesAtomic(path,data)
}

func detectChampionImageType(data []byte)(string,string){
	switch{
	case len(data)>=8&&string(data[:8])=="\x89PNG\r\n\x1a\n":return "image/png",".png"
	case len(data)>=3&&data[0]==0xff&&data[1]==0xd8&&data[2]==0xff:return "image/jpeg",".jpg"
	case len(data)>=6&&(string(data[:6])=="GIF87a"||string(data[:6])=="GIF89a"):return "image/gif",".gif"
	case len(data)>=12&&string(data[:4])=="RIFF"&&string(data[8:12])=="WEBP":return "image/webp",".webp"
	default:return "",""
	}
}
