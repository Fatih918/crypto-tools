import Link from "next/link";

const capabilities = [
  {
    index: "01",
    title: "Market intelligence",
    description: "Asset discovery and market context from configured data providers.",
    status: "Planned",
  },
  {
    index: "02",
    title: "Quantitative research",
    description: "Indicators, pattern analysis, and reproducible historical research.",
    status: "Planned",
  },
  {
    index: "03",
    title: "Backtesting",
    description: "Strategy simulation with explicit execution costs and data provenance.",
    status: "Planned",
  },
];

export default function HomePage() {
  return (
    <main className="workspace">
      <header className="topbar">
        <Link className="brand" href="/" aria-label="CIP home">
          <span className="brand-mark">C</span>
          <span>CIP</span>
        </Link>
        <div className="topbar-meta">
          <span className="status-dot" aria-hidden="true" />
          <span>Frontend foundation</span>
        </div>
      </header>

      <section className="hero" aria-labelledby="page-title">
        <p className="eyebrow">CRYPTO INTELLIGENCE PLATFORM</p>
        <h1 id="page-title">
          Research the market.
          <br />
          <span>Understand the evidence.</span>
        </h1>
        <p className="hero-copy">
          A focused workspace for market intelligence, technical research, and
          quantitative strategy validation.
        </p>
        <div className="foundation-note" role="status">
          <span className="note-indicator" aria-hidden="true" />
          <span>Web application scaffold is running. Backend data is not connected yet.</span>
        </div>
      </section>

      <section className="capabilities" aria-labelledby="capabilities-title">
        <div className="section-heading">
          <div>
            <p className="eyebrow">PLATFORM MODULES</p>
            <h2 id="capabilities-title">Research capabilities</h2>
          </div>
          <span className="section-count">03 MODULES</span>
        </div>
        <div className="capability-grid">
          {capabilities.map((item) => (
            <article className="capability-card" key={item.index}>
              <div className="card-topline">
                <span className="card-index">{item.index}</span>
                <span className="planned-label">{item.status}</span>
              </div>
              <h3>{item.title}</h3>
              <p>{item.description}</p>
            </article>
          ))}
        </div>
      </section>

      <footer className="footer">
        <span>LOCAL-FIRST · WEB PRIMARY</span>
        <span>Research tooling, not financial advice.</span>
      </footer>
    </main>
  );
}
