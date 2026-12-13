package trainingcore

import (
	"math"
	"testing"
)

func TestParallelLocalGradientMatchesSerialReference(t *testing.T) {
	model:=NewModel(43)
	tokens:=make([]byte,4096)
	for i:=range tokens { tokens[i]=byte((i*29+i/7)%256) }
	serial,err:=ComputeGradient("parallel-local",5,2,model,tokens)
	if err!=nil { t.Fatal(err) }
	parallel,err:=ComputeGradientWithWorkers("parallel-local",5,2,model,tokens,4)
	if err!=nil { t.Fatal(err) }
	if parallel.SampleCount!=serial.SampleCount || parallel.ModelSHA256!=serial.ModelSHA256 {
		t.Fatalf("parallel gradient metadata differs: serial=%+v parallel=%+v",serial,parallel)
	}
	close:=func(a,b float64)bool{return math.Abs(a-b)<=1e-10*math.Max(1,math.Max(math.Abs(a),math.Abs(b)))}
	if !close(parallel.Loss,serial.Loss) { t.Fatalf("loss mismatch: %.12f vs %.12f",parallel.Loss,serial.Loss) }
	for i:=range serial.Embedding { if !close(parallel.Embedding[i],serial.Embedding[i]) { t.Fatalf("embedding mismatch at %d",i) } }
	for i:=range serial.OutputWeight { if !close(parallel.OutputWeight[i],serial.OutputWeight[i]) { t.Fatalf("output weight mismatch at %d",i) } }
	for i:=range serial.OutputBias { if !close(parallel.OutputBias[i],serial.OutputBias[i]) { t.Fatalf("output bias mismatch at %d",i) } }
}

func TestParallelGradientRejectsInvalidWorkerCounts(t *testing.T) {
	model:=NewModel(3)
	for _,workers:=range []int{0,MaxWorldSize+1} {
		if _,err:=ComputeGradientWithWorkers("invalid-workers",0,0,model,[]byte("training data"),workers);err==nil {
			t.Fatalf("worker count %d was accepted",workers)
		}
	}
}
