import { describe, expect, it, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MonitorFormDialog } from "@/features/monitors/monitor-form";
import { api, ApiError } from "@/lib/api";

vi.mock("@/lib/api", async () => {
  const actual = await vi.importActual<typeof import("@/lib/api")>("@/lib/api");
  return {
    ...actual,
    api: {
      ...actual.api,
      createMonitor: vi.fn(),
      updateMonitor: vi.fn(),
    },
  };
});

function renderForm(onOpenChange = vi.fn()) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <MonitorFormDialog
        open
        onOpenChange={onOpenChange}
        channels={[
          {
            id: "11111111-1111-4111-8111-111111111111",
            type: "smtp",
            name: "Ops Email",
            enabled: true,
            summary: "email",
            created_at: "",
            updated_at: "",
          },
        ]}
      />
    </QueryClientProvider>,
  );
  return { onOpenChange, qc };
}

describe("MonitorFormDialog", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("submits a valid create payload including channel binding", async () => {
    const create = vi.mocked(api.createMonitor).mockResolvedValue({} as never);
    const { onOpenChange } = renderForm();
    const user = userEvent.setup();

    await user.type(screen.getByLabelText("Name"), "Docs API");
    await user.type(screen.getByLabelText("URL"), "https://api.example.com/health");
    const interval = screen.getByLabelText("Interval (seconds)");
    await user.clear(interval);
    await user.type(interval, "30");
    await user.click(screen.getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "Create monitor" }));

    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    expect(create).toHaveBeenCalledWith(
      expect.objectContaining({
        name: "Docs API",
        url: "https://api.example.com/health",
        method: "GET",
        interval_seconds: 30,
        timeout_ms: 10000,
        channel_ids: ["11111111-1111-4111-8111-111111111111"],
      }),
    );
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("shows server validation field errors and keeps the dialog open", async () => {
    const create = vi.mocked(api.createMonitor).mockRejectedValue(
      new ApiError(422, "validation_error", "Validation failed.", { url: "URL rejected: destination address is not public" }),
    );
    const { onOpenChange } = renderForm();
    const user = userEvent.setup();

    await user.type(screen.getByLabelText("Name"), "Blocked");
    await user.type(screen.getByLabelText("URL"), "http://10.0.0.1/health");
    await user.click(screen.getByRole("button", { name: "Create monitor" }));

    expect(await screen.findByText("URL rejected: destination address is not public")).toBeInTheDocument();
    expect(screen.getByText("Validation failed.")).toBeInTheDocument();
    expect(create).toHaveBeenCalled();
    expect(onOpenChange).not.toHaveBeenCalled();
  });

  it("warns about sensitive query strings", async () => {
    renderForm();
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("URL"), "https://api.example.com/health?token=secret");
    expect(await screen.findByText(/looks like it contains a secret/i)).toBeInTheDocument();
  });
});
