package mv
import ("context"; "os"; "testing"; "time")
func TestLiveNetEaseMVEndpoints(t *testing.T) {
 if os.Getenv("MYLIVEHUB_MV_LIVE_TEST") != "1" { t.Skip("live test disabled"); return }
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second); defer cancel()
 client:=NewAPIClient(nil)
 search,err:=client.Search(ctx,"周杰伦",10,0,""); if err!=nil { t.Fatalf("search: %v",err) }
 items:=ExtractMVItems(search); if len(items)==0 { t.Fatalf("no parseable MV results: %#v",search) }
 t.Logf("search returned %d results; first=%s %s",len(items),items[0].ID,items[0].Title)
 checks:=[]struct{name string; call func()(map[string]any,error)}{
 {"latest",func()(map[string]any,error){return client.Latest(ctx,"全部",5,"")}},
 {"all",func()(map[string]any,error){return client.ListAll(ctx,"全部","全部","上升最快",5,0,"")}},
 {"exclusive",func()(map[string]any,error){return client.Exclusive(ctx,5,0,"")}},
 {"personalized",func()(map[string]any,error){return client.Personalized(ctx,"")}},
 {"top",func()(map[string]any,error){return client.Top(ctx,"全部",5,0,"")}},
 }
 for _,c:=range checks { result,e:=c.call(); if e!=nil {t.Errorf("%s: %v",c.name,e)} else {t.Logf("%s returned %d items",c.name,len(ExtractMVItems(result)))} }
 if _,err:=client.Detail(ctx,items[0].ID,""); err!=nil {t.Errorf("detail: %v",err)}
 if _,err:=client.PlaybackURL(ctx,items[0].ID,720,""); err!=nil {t.Errorf("playback URL: %v",err)}
}
func TestLiveNetEaseQRLoginBootstrap(t *testing.T) {
 if os.Getenv("MYLIVEHUB_MV_LIVE_TEST") != "1" { t.Skip("live test disabled"); return }
 ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second); defer cancel()
 manager,err:=NewAuthManager(&memoryCredentialStore{},nil); if err!=nil {t.Fatal(err)}
 session,err:=manager.BeginLogin(ctx); if err!=nil {t.Fatalf("QR bootstrap: %v",err)}
 if session.ID=="" || session.QRCodeURL=="" || session.QRCodeDataURL=="" {t.Fatalf("incomplete QR session: %#v",session)}
 t.Logf("QR bootstrap succeeded; expires=%s",session.ExpiresAt.Format(time.RFC3339))
}
