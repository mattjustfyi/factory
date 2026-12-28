// Package graphfiles embeds the graph's schema and example queries, so the
// chatbot's prompt always describes the graph as it is.
package graphfiles

import "embed"

// Schema is the GraphQL schema that's loaded into Dgraph.
//
//go:embed schema.graphql
var Schema string

// Queries holds the example queries, in queries/. The DQL one is left out:
// the chatbot can only send GraphQL.
//
//go:embed queries/*.graphql
var Queries embed.FS
