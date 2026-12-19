import { useEffect, useState } from "react";
import { useSearchParams } from "react-router";

// The token of an emailed link (`?token=…`), read once into memory. The query
// is then removed from the address (same path, nothing after it), so the token
// is not left in the history, copied with the URL or kept by a bookmark. A
// reload therefore finds no token and shows the page's "link is not valid"
// state.
export function useLinkToken(): string {
  const [params] = useSearchParams();
  const [token] = useState(() => params.get("token") ?? "");

  useEffect(() => {
    if (window.location.search !== "" || window.location.hash !== "") {
      window.history.replaceState(
        window.history.state,
        "",
        window.location.pathname,
      );
    }
  }, []);

  return token;
}
