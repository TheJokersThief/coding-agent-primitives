package github

const stateQuery = `
query($owner: String!, $repo: String!, $number: Int!,
  $needChecks: Boolean!, $needReviews: Boolean!, $needComments: Boolean!,
  $checks: String, $reviews: String, $comments: String) {
  viewer { login }
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      state
      mergeable
      isDraft
      headRefOid
      author { login }
      commits(last: 1) @include(if: $needChecks) {
        nodes { commit { oid statusCheckRollup {
          contexts(first: 100, after: $checks) {
            pageInfo { hasNextPage endCursor }
            nodes {
              __typename
              ... on CheckRun {
                name status conclusion startedAt detailsUrl
                checkSuite { workflowRun { event workflow { name } } }
              }
              ... on StatusContext { context state targetUrl }
            }
          }
        } } }
      }
      reviews(first: 100, after: $reviews) @include(if: $needReviews) {
        pageInfo { hasNextPage endCursor }
        nodes { fullDatabaseId comments { totalCount } state authorAssociation authorCanPushToRepository author { __typename login } }
      }
      comments(first: 100, after: $comments) @include(if: $needComments) {
        pageInfo { hasNextPage endCursor }
        nodes { fullDatabaseId authorAssociation author { __typename login } }
      }
    }
  }
}
`
