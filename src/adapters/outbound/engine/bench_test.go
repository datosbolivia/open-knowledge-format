package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

func BenchmarkInMemTabularQueryEngine_ExecuteSQL(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("id,departamento,categoria,valor\n")
	depts := []string{"LPZ", "SCZ", "CBBA", "ORU", "PTS", "TJA", "CHQ", "BEN", "PAN"}
	for i := 0; i < 1000; i++ {
		sb.WriteString(fmt.Sprintf("%d,%s,cat_%d,%d\n", i, depts[i%len(depts)], i%10, i*10))
	}
	csvPath := filepath.Join(b.TempDir(), "dataset.csv")
	if err := os.WriteFile(csvPath, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}

	eng := NewInMemTabularQueryEngine()
	req := domain.SQLQueryRequest{
		SQLQuery: "SELECT id, departamento, valor FROM 'ine:censo:personas' WHERE departamento = 'LPZ' LIMIT 25",
		Bindings: map[string]domain.TableBinding{
			"ine:censo:personas": {
				Name:         "ine:censo:personas",
				PhysicalPath: csvPath,
				Format:       "csv",
			},
		},
	}
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := eng.ExecuteSQL(ctx, req)
		if err != nil || res.RowCount != 25 {
			b.Fatalf("ExecuteSQL failed: res=%+v err=%v", res, err)
		}
	}
}
