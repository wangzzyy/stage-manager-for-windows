package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLatestJoinsProxyAndDirectErrors(t *testing.T) {
	s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){http.Error(w,"proxy fallback test",http.StatusBadGateway)}))
	defer s.Close()
	proxyURL,_:=url.Parse("http://127.0.0.1:1")
	ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
	defer cancel()
	_,err:=Latest(ctx,s.URL,func(*http.Request)(*url.URL,error){return proxyURL,nil})
	if err==nil { t.Fatal("expected both proxy and direct request to fail") }
	if !strings.Contains(err.Error(),"502 Bad Gateway") { t.Fatalf("direct error missing from joined error: %v",err) }
}
