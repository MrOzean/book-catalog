// probe-browse замеряет стоимость фильтрованного browse-запроса к Bleve-индексу
// в разных конфигурациях запроса (scoring on/off, must vs filter context).
// Индекс открывается read-only, каталог не изменяется.
//
//	go run ./cmd/probe-browse [путь-к-индексу]
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/blevesearch/bleve/v2"
	_ "github.com/blevesearch/bleve/v2/analysis/lang/cjk"
	_ "github.com/blevesearch/bleve/v2/analysis/lang/de"
	_ "github.com/blevesearch/bleve/v2/analysis/lang/en"
	_ "github.com/blevesearch/bleve/v2/analysis/lang/es"
	_ "github.com/blevesearch/bleve/v2/analysis/lang/ru"
	"github.com/blevesearch/bleve/v2/search/query"
)

const pageSize = 25 // PageSize+1, как в Engine.Search

func main() {
	path := "data/search/publications.bleve"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	index, err := bleve.OpenUsing(path, map[string]interface{}{"read_only": true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "open index:", err)
		os.Exit(1)
	}
	defer index.Close()

	cases := []struct {
		name  string
		query func() query.Query
		score string
		sort  []string
		size  int
	}{
		{"available, must, score on (текущее)", availableMustQuery, "", []string{"sortTitle", "id"}, pageSize},
		{"available, must, score none", availableMustQuery, bleve.ScoreNone, []string{"sortTitle", "id"}, pageSize},
		{"available, size=0 (только подсчёт)", availableMustQuery, bleve.ScoreNone, nil, 0},
		{"available, sort=id", availableMustQuery, bleve.ScoreNone, []string{"id"}, pageSize},
		{"available, sort=createdAt", availableMustQuery, bleve.ScoreNone, []string{"createdAt", "id"}, pageSize},
		{"match_all, sort=sortTitle", matchAllQuery, bleve.ScoreNone, []string{"sortTitle", "id"}, pageSize},
		{"match_all, size=0", matchAllQuery, bleve.ScoreNone, nil, 0},
		{"fb2+missing, must, score none", fb2MissingQuery, bleve.ScoreNone, []string{"sortTitle", "id"}, pageSize},
		{"fb2+missing, sort=id", fb2MissingQuery, bleve.ScoreNone, []string{"id"}, pageSize},
	}

	for _, tc := range cases {
		// Прогон 1 — холодный (прогрев кэшей сегментов), далее замеры.
		run(index, tc.query(), tc.score, tc.sort, tc.size)
		var total time.Duration
		const repeats = 3
		for range repeats {
			total += run(index, tc.query(), tc.score, tc.sort, tc.size)
		}
		fmt.Printf("%-45s %v\n", tc.name, total/repeats)
	}
}

func run(index bleve.Index, q query.Query, score string, sort []string, size int) time.Duration {
	request := bleve.NewSearchRequestOptions(q, size, 0, false)
	if sort != nil {
		request.SortBy(sort)
	}
	request.Score = score
	start := time.Now()
	result, err := index.SearchInContext(context.Background(), request)
	if err != nil {
		fmt.Fprintln(os.Stderr, "search:", err)
		os.Exit(1)
	}
	_ = result
	return time.Since(start)
}

func matchAllQuery() query.Query { return bleve.NewMatchAllQuery() }

func term(field, value string) query.Query {
	q := bleve.NewTermQuery(value)
	q.SetField(field)
	return q
}

func availableMustQuery() query.Query {
	return query.NewBooleanQuery([]query.Query{term("availability", "available"), bleve.NewMatchAllQuery()}, nil, nil)
}

func availableFilterQuery() query.Query {
	boolean := query.NewBooleanQuery(nil, nil, nil)
	boolean.AddMust(bleve.NewMatchAllQuery())
	boolean.AddFilter(term("availability", "available"))
	return boolean
}

func fb2MissingQuery() query.Query {
	return query.NewBooleanQuery([]query.Query{
		term("format", "fb2"), term("availability", "missing"), bleve.NewMatchAllQuery(),
	}, nil, nil)
}

func epubMissingQuery() query.Query {
	return query.NewBooleanQuery([]query.Query{
		term("format", "epub"), term("availability", "missing"), bleve.NewMatchAllQuery(),
	}, nil, nil)
}
