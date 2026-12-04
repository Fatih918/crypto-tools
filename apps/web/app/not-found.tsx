import Link from "next/link";

export default function NotFound() {
  return (
    <main className="route-state">
      <p className="eyebrow">404 · NOT FOUND</p>
      <h1>Page not found.</h1>
      <p className="route-state-copy">
        The requested page does not exist or may have been moved.
      </p>
      <Link className="route-home-link" href="/">
        Return to workspace
      </Link>
    </main>
  );
}
