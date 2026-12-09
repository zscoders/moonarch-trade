import { Skeleton } from "./ui/skeleton";

export default function Loading() {
  return (
    <main className="loading">
      <Skeleton variant="metrics" label="Loading workspace" />
      <div className="panel stack"><Skeleton variant="table" label="Loading activity" /></div>
    </main>
  );
}
