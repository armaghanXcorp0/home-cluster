package main
import("context";"encoding/json";"errors";"flag";"fmt";"os";"os/signal";"syscall";"time"
"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/discovery"
"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/inventory"
"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/localapi"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/pairtransport")
const version="0.1.0-dev"
func main(){if len(os.Args)<2{usage();os.Exit(2)};var err error
switch os.Args[1]{case "version","--version":fmt.Printf("HomeCluster Node Agent %s\n",version)
case "inventory":var host inventory.HostInventory;host,err=inventory.Collect();if err==nil{enc:=json.NewEncoder(os.Stdout);enc.SetIndent("","  ");err=enc.Encode(host)}
case "serve":err=serve()
case "discover":err=discoverPeers(os.Args[2:])
case "help","--help","-h":usage()
default:fmt.Fprintf(os.Stderr,"unknown command %q\n",os.Args[1]);usage();os.Exit(2)}
if err!=nil{fmt.Fprintln(os.Stderr,"homecluster-agent:",err);os.Exit(1)}}
func serve()error{token,err:=localapi.LoadOrCreateToken();if err!=nil{return err};server,err:=localapi.NewServer(token,version,inventory.Collect);if err!=nil{return err};ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop();fmt.Printf("HomeCluster agent %s listening on %s (loopback only)\n",version,localapi.ListenAddress);return server.Serve(ctx)}
func discoverPeers(args []string)error{flags:=flag.NewFlagSet("discover",flag.ContinueOnError);seconds:=flags.Int("seconds",5,"discovery window in seconds");if err:=flags.Parse(args);err!=nil{return err};if *seconds<1||*seconds>60{return errors.New("discovery window must be between 1 and 60 seconds")};ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(*seconds+2)*time.Second);defer cancel();candidates,err:=discovery.Browse(ctx,time.Duration(*seconds)*time.Second);if err!=nil{return err};enc:=json.NewEncoder(os.Stdout);enc.SetIndent("","  ");return enc.Encode(candidates)}
func usage(){fmt.Println("HomeCluster Node Agent\n\nUsage:\n  homecluster-agent version\n  homecluster-agent inventory\n  homecluster-agent serve\n  homecluster-agent discover [--seconds 5]\n  homecluster-agent help")}
